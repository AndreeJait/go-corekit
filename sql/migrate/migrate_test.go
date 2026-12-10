package migrate_test

import (
	"bytes"
	"context"
	"database/sql"
	"embed"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	_ "github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/testcontainers/testcontainers-go"
	tcmysql "github.com/testcontainers/testcontainers-go/modules/mysql"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/AndreeJait/go-corekit/sql/migrate"
)

// Test servers, started once in TestMain.
var servers = map[migrate.Dialect]struct{ driver, dsn string }{}

func TestMain(m *testing.M) {
	flag.Parse()
	if testing.Short() {
		log.Print("-short: skipping integration tests (they need Docker)")
		os.Exit(0)
	}
	ctx := context.Background()
	var (
		wg   sync.WaitGroup
		pg   *tcpostgres.PostgresContainer
		my   *tcmysql.MySQLContainer
		errs [2]error
	)
	wg.Go(func() { pg, errs[0] = tcpostgres.Run(ctx, "postgres:17-alpine", tcpostgres.BasicWaitStrategies()) })
	wg.Go(func() {
		for range 2 { // MySQL is slow to start and flaked once in H12: one retry
			if my, errs[1] = tcmysql.Run(ctx, "mysql:8.4"); errs[1] == nil {
				return
			}
			_ = testcontainers.TerminateContainer(my)
		}
	})
	wg.Wait()
	if errs[0] != nil || errs[1] != nil {
		log.Fatalf("start databases: postgres: %v, mysql: %v", errs[0], errs[1])
	}
	pgDSN, _ := pg.ConnectionString(ctx, "sslmode=disable")
	myDSN, _ := my.ConnectionString(ctx, "parseTime=true")
	servers[migrate.Postgres] = struct{ driver, dsn string }{"pgx", pgDSN}
	servers[migrate.MySQL] = struct{ driver, dsn string }{"mysql", myDSN}
	code := m.Run()
	_ = testcontainers.TerminateContainer(pg)
	_ = testcontainers.TerminateContainer(my)
	os.Exit(code)
}

// files returns two migrations whose tables carry prefix, so tests can
// share a database.
func files(prefix string) fstest.MapFS {
	return fstest.MapFS{
		"db/00001_users.sql": {Data: []byte(fmt.Sprintf(
			"-- +goose Up\nCREATE TABLE %[1]s_users (id INT PRIMARY KEY);\n-- +goose Down\nDROP TABLE %[1]s_users;\n", prefix))},
		"db/00002_orders.sql": {Data: []byte(fmt.Sprintf(
			"-- +goose Up\nCREATE TABLE %[1]s_orders (id INT PRIMARY KEY);\n-- +goose Down\nDROP TABLE %[1]s_orders;\n", prefix))},
	}
}

func open(t *testing.T, d migrate.Dialect) *sql.DB {
	t.Helper()
	s := servers[d]
	db, err := sql.Open(s.driver, s.dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func hasTable(t *testing.T, db *sql.DB, table string) bool {
	t.Helper()
	_, err := db.ExecContext(t.Context(), "SELECT 1 FROM "+table+" WHERE 1 = 0")
	return err == nil
}

func forEachDialect(t *testing.T, fn func(t *testing.T, d migrate.Dialect, prefix string)) {
	for _, d := range []migrate.Dialect{migrate.Postgres, migrate.MySQL} {
		t.Run(string(d), func(t *testing.T) {
			t.Parallel()
			prefix := strings.ToLower(strings.NewReplacer("/", "_", "-", "_").Replace(t.Name()))
			fn(t, d, prefix)
		})
	}
}

func TestUpDownUp(t *testing.T) {
	forEachDialect(t, func(t *testing.T, d migrate.Dialect, p string) {
		db, ctx := open(t, d), t.Context()
		m, err := migrate.New(db, d, files(p), migrate.WithDir("db"), migrate.WithTable(p+"_version"))
		if err != nil {
			t.Fatal(err)
		}
		if err := m.Up(ctx); err != nil {
			t.Fatal(err)
		}
		if v, err := m.Version(ctx); err != nil || v != 2 || !hasTable(t, db, p+"_orders") {
			t.Fatalf("after up: version %d, %v", v, err)
		}
		if err := m.Up(ctx); err != nil {
			t.Fatalf("second up (nothing pending): %v", err)
		}
		if err := m.Down(ctx); err != nil {
			t.Fatal(err)
		}
		if v, _ := m.Version(ctx); v != 1 || hasTable(t, db, p+"_orders") || !hasTable(t, db, p+"_users") {
			t.Fatalf("after down: version %d", v)
		}
		if err := m.DownTo(ctx, 0); err != nil {
			t.Fatal(err)
		}
		if v, _ := m.Version(ctx); v != 0 || hasTable(t, db, p+"_users") {
			t.Fatalf("after down-to 0: version %d", v)
		}
		if err := m.Up(ctx); err != nil || !hasTable(t, db, p+"_orders") {
			t.Fatalf("up again: %v", err)
		}
	})
}

// Several instances starting at once: the lock lets one apply, the others
// find nothing pending.
func TestConcurrentUp(t *testing.T) {
	forEachDialect(t, func(t *testing.T, d migrate.Dialect, p string) {
		db := open(t, d)
		var wg sync.WaitGroup
		errs := make([]error, 4)
		for i := range errs {
			wg.Go(func() {
				m, err := migrate.New(db, d, files(p), migrate.WithDir("db"), migrate.WithTable(p+"_version"))
				if err == nil {
					err = m.Up(t.Context())
				}
				errs[i] = err
			})
		}
		wg.Wait()
		for i, err := range errs {
			if err != nil {
				t.Errorf("instance %d: %v", i, err)
			}
		}
		if !hasTable(t, db, p+"_orders") {
			t.Fatal("migrations not applied")
		}
	})
}

func TestRun(t *testing.T) {
	forEachDialect(t, func(t *testing.T, d migrate.Dialect, p string) {
		db, ctx := open(t, d), t.Context()
		m, err := migrate.New(db, d, files(p), migrate.WithDir("db"), migrate.WithTable(p+"_version"))
		if err != nil {
			t.Fatal(err)
		}
		run := func(args ...string) (string, error) {
			var out bytes.Buffer
			err := m.Run(ctx, args, &out)
			return out.String(), err
		}
		if out, err := run("sideways"); err == nil || !strings.Contains(out, "usage:") {
			t.Fatalf("bad command: out %q, err %v; want usage and error", out, err)
		}
		if out, err := run("status"); err != nil || strings.Count(out, "pending") != 2 {
			t.Fatalf("status before up: %q, %v", out, err)
		}
		if _, err := run("up"); err != nil {
			t.Fatal(err)
		}
		if out, err := run("version"); err != nil || out != "2\n" {
			t.Fatalf("version: %q, %v", out, err)
		}
		if out, _ := run("status"); strings.Count(out, "applied") != 2 || !strings.Contains(out, "00001_users.sql") {
			t.Fatalf("status after up: %q", out)
		}
		if _, err := run("down"); err != nil {
			t.Fatal(err)
		}
		if _, err := run("down-to", "0"); err != nil {
			t.Fatal(err)
		}
		if out, _ := run("version"); out != "0\n" {
			t.Fatalf("version after down-to 0: %q", out)
		}
		for _, bad := range [][]string{nil, {"sideways"}, {"down-to"}, {"down-to", "x"}, {"down-to", "-1"}, {"up", "extra"}} {
			if _, err := run(bad...); err == nil {
				t.Errorf("Run(%q): want error", bad)
			}
		}
	})
}

func TestNewErrors(t *testing.T) {
	db := open(t, migrate.Postgres)
	if _, err := migrate.New(db, "sqlite", files("x")); err == nil || !strings.Contains(err.Error(), "unsupported dialect") {
		t.Fatalf("bad dialect: %v", err)
	}
	if _, err := migrate.New(db, migrate.Postgres, files("x"), migrate.WithDir("../nope")); err == nil {
		t.Fatal("bad dir: want error")
	}
	bad := fstest.MapFS{"00001_a.sql": {Data: []byte("-- +goose Up\nSELECT 1;\n")}, "00001_b.sql": {Data: []byte("-- +goose Up\nSELECT 1;\n")}}
	if _, err := migrate.New(db, migrate.Postgres, bad); err == nil {
		t.Fatal("duplicate versions: want error")
	}
}

func TestFailedMigrationStops(t *testing.T) {
	forEachDialect(t, func(t *testing.T, d migrate.Dialect, p string) {
		db, ctx := open(t, d), t.Context()
		fsys := files(p)
		fsys["db/00003_broken.sql"] = &fstest.MapFile{Data: []byte("-- +goose Up\nCREATE TABLE oops (;\n")}
		m, err := migrate.New(db, d, fsys, migrate.WithDir("db"), migrate.WithTable(p+"_version"))
		if err != nil {
			t.Fatal(err)
		}
		if err := m.Up(ctx); err == nil || !strings.Contains(err.Error(), "00003_broken.sql") {
			t.Fatalf("err = %v, want failure naming the file", err)
		}
		if v, _ := m.Version(ctx); v != 2 {
			t.Fatalf("version = %d, want 2 (stop before the broken file)", v)
		}
	})
}

//go:embed testdata/migrations/*.sql
var exampleMigrations embed.FS

func Example() {
	db, err := sql.Open("pgx", os.Getenv("POSTGRES_URL")) // or stdlib.OpenDBFromPool(pool)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()

	m, err := migrate.New(db, migrate.Postgres, exampleMigrations, migrate.WithDir("testdata/migrations"))
	if err != nil {
		fmt.Println(err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	fmt.Println(m.Up(ctx))
}
