// Package migrate runs SQL migrations with goose's Provider API (no global
// state), from files embedded in the binary. It works for Postgres and MySQL.
//
//	//go:embed migrations/*.sql
//	var migrations embed.FS
//
//	m, err := migrate.New(db, migrate.Postgres, migrations, migrate.WithDir("migrations"))
//	if err != nil {
//		return err
//	}
//	err = m.Up(ctx) // on start, or from a migrate command: m.Run(ctx, os.Args[1:], os.Stdout)
//
// db is a *sql.DB. With a pgx pool, get one from stdlib.OpenDBFromPool(pool)
// (github.com/jackc/pgx/v5/stdlib).
//
// Migration files use goose's format: <version>_<name>.sql with
// "-- +goose Up" and "-- +goose Down" sections. See
// https://pressly.github.io/goose/documentation/annotations/.
//
// Several instances may start at once: migrations are locked (a Postgres
// advisory lock, or a lock table on MySQL), so only one instance applies
// them and the others wait.
package migrate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"strconv"
	"time"

	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"
)

// Dialect is the SQL dialect of the database.
type Dialect string

// Supported dialects.
const (
	Postgres Dialect = "postgres"
	MySQL    Dialect = "mysql"
)

// Option configures [New].
type Option func(*settings)

type settings struct {
	dir    string
	table  string
	logger *slog.Logger
}

// WithDir reads migrations from dir inside fsys, e.g. "migrations" for an
// embed.FS with //go:embed migrations/*.sql. The default is the root.
func WithDir(dir string) Option { return func(s *settings) { s.dir = dir } }

// WithTable sets the version table name. The default is goose_db_version.
func WithTable(name string) Option { return func(s *settings) { s.table = name } }

// WithLogger logs each applied migration to l. The default logs nothing.
func WithLogger(l *slog.Logger) Option { return func(s *settings) { s.logger = l } }

// Migrator applies migrations to one database.
type Migrator struct {
	p *goose.Provider
}

// New returns a Migrator for db. It reads and checks the migration files
// but does not touch the database.
func New(db *sql.DB, dialect Dialect, fsys fs.FS, opts ...Option) (*Migrator, error) {
	var s settings
	for _, o := range opts {
		o(&s)
	}
	if s.dir != "" && s.dir != "." {
		sub, err := fs.Sub(fsys, s.dir)
		if err != nil {
			return nil, fmt.Errorf("migrate: dir %s: %w", s.dir, err)
		}
		fsys = sub
	}

	var gd goose.Dialect
	popts := []goose.ProviderOption{goose.WithDisableGlobalRegistry(true)}
	switch dialect {
	case Postgres:
		gd = goose.DialectPostgres
		l, err := lock.NewPostgresSessionLocker()
		if err != nil {
			return nil, fmt.Errorf("migrate: locker: %w", err)
		}
		popts = append(popts, goose.WithSessionLocker(l))
	case MySQL:
		gd = goose.DialectMySQL
		l, err := lock.NewMySQLTableLocker()
		if err != nil {
			return nil, fmt.Errorf("migrate: locker: %w", err)
		}
		popts = append(popts, goose.WithLocker(l))
	default:
		return nil, fmt.Errorf("migrate: unsupported dialect %q", dialect)
	}
	if s.table != "" {
		popts = append(popts, goose.WithTableName(s.table))
	}
	if s.logger != nil {
		popts = append(popts, goose.WithSlog(s.logger), goose.WithVerbose(true))
	}

	p, err := goose.NewProvider(gd, db, fsys, popts...)
	if err != nil {
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return &Migrator{p: p}, nil
}

// Up applies all pending migrations.
func (m *Migrator) Up(ctx context.Context) error {
	if _, err := m.p.Up(ctx); err != nil {
		return wrap("up", err)
	}
	return nil
}

// Down rolls back the latest applied migration.
func (m *Migrator) Down(ctx context.Context) error {
	if _, err := m.p.Down(ctx); err != nil {
		return wrap("down", err)
	}
	return nil
}

// DownTo rolls back migrations until version is the latest applied one.
// DownTo(ctx, 0) rolls back everything.
func (m *Migrator) DownTo(ctx context.Context, version int64) error {
	if _, err := m.p.DownTo(ctx, version); err != nil {
		return wrap(fmt.Sprintf("down to %d", version), err)
	}
	return nil
}

// wrap names the failed file, which goose's error leaves out.
func wrap(op string, err error) error {
	var pe *goose.PartialError
	if errors.As(err, &pe) && pe.Failed != nil && pe.Failed.Source != nil {
		return fmt.Errorf("migrate: %s: %s: %w", op, pe.Failed.Source.Path, pe.Err)
	}
	return fmt.Errorf("migrate: %s: %w", op, err)
}

// Version returns the latest applied version, 0 if none.
func (m *Migrator) Version(ctx context.Context) (int64, error) {
	v, err := m.p.GetDBVersion(ctx)
	if err != nil {
		return 0, fmt.Errorf("migrate: version: %w", err)
	}
	return v, nil
}

// Status is the state of one migration file.
type Status struct {
	Version   int64
	Path      string
	Applied   bool
	AppliedAt time.Time // zero if not applied
}

// Status lists every migration file, oldest first, with its state.
func (m *Migrator) Status(ctx context.Context) ([]Status, error) {
	list, err := m.p.Status(ctx)
	if err != nil {
		return nil, fmt.Errorf("migrate: status: %w", err)
	}
	out := make([]Status, 0, len(list))
	for _, st := range list {
		out = append(out, Status{
			Version:   st.Source.Version,
			Path:      st.Source.Path,
			Applied:   st.State == goose.StateApplied,
			AppliedAt: st.AppliedAt,
		})
	}
	return out, nil
}

// Usage is the help text of [Migrator.Run].
const Usage = `usage: migrate <command>

commands:
  up             apply all pending migrations
  down           roll back the latest migration
  down-to <ver>  roll back until <ver> is the latest (0 = all)
  status         list migrations and whether they are applied
  version        print the latest applied version
`

// Run is a small command line for a cmd/migrate binary:
//
//	err := m.Run(ctx, os.Args[1:], os.Stdout)
//
// It runs one of the commands in [Usage] and writes the result to w. On a
// missing or unknown command it writes [Usage] to w and returns an error.
func (m *Migrator) Run(ctx context.Context, args []string, w io.Writer) error {
	cmd := ""
	if len(args) > 0 {
		cmd = args[0]
	}
	switch {
	case cmd == "up" && len(args) == 1:
		return m.Up(ctx)
	case cmd == "down" && len(args) == 1:
		return m.Down(ctx)
	case cmd == "down-to" && len(args) == 2:
		v, err := strconv.ParseInt(args[1], 10, 64)
		if err != nil || v < 0 {
			return fmt.Errorf("migrate: down-to: bad version %q", args[1])
		}
		return m.DownTo(ctx, v)
	case cmd == "status" && len(args) == 1:
		list, err := m.Status(ctx)
		if err != nil {
			return err
		}
		for _, s := range list {
			applied := "pending"
			if s.Applied {
				applied = "applied " + s.AppliedAt.UTC().Format(time.RFC3339)
			}
			fmt.Fprintf(w, "%-16d %-40s %s\n", s.Version, s.Path, applied)
		}
		return nil
	case cmd == "version" && len(args) == 1:
		v, err := m.Version(ctx)
		if err != nil {
			return err
		}
		fmt.Fprintln(w, v)
		return nil
	default:
		fmt.Fprint(w, Usage)
		return fmt.Errorf("migrate: bad command %q", args)
	}
}
