// Package mysql connects to MySQL through database/sql and
// go-sql-driver/mysql. Transactions use [sqldb.Manager] from the root
// module, which implements the [sqldb.TxManager] port for any *sql.DB:
//
//	db, err := mysql.Open(ctx, cfg.MySQL)
//	if err != nil {
//		return err
//	}
//	defer db.Close()
//
//	txm := sqldb.NewManager(db)
//	repo := NewOrderRepo(txm)           // repo calls sqlcgen.New(txm.DB(ctx))
//	svc := NewOrderService(repo, txm)   // service depends on sqldb.TxManager
//	checks.Add("mysql", mysql.Check(db))
package mysql

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"time"

	mysqldrv "github.com/go-sql-driver/mysql"

	"github.com/AndreeJait/go-corekit/health"
)

// Config is the connection configuration. It has env tags for the config
// package:
//
//	type Config struct {
//		MySQL mysql.Config `envPrefix:"MYSQL_"` // MYSQL_DSN, MYSQL_MAX_OPEN_CONNS, ...
//	}
type Config struct {
	// DSN is a go-sql-driver data source name, e.g.
	// user:pass@tcp(localhost:3306)/app.
	DSN string `env:"DSN" required:"true"`
	// MaxOpenConns is the largest number of open connections.
	MaxOpenConns int `env:"MAX_OPEN_CONNS" default:"10"`
	// MaxIdleConns is the largest number of idle connections kept open.
	MaxIdleConns int `env:"MAX_IDLE_CONNS" default:"10"`
	// ConnMaxLifetime closes connections older than this. Keep it below the
	// server's wait_timeout.
	ConnMaxLifetime time.Duration `env:"CONN_MAX_LIFETIME" default:"1h"`
	// ConnMaxIdleTime closes connections idle for longer than this.
	ConnMaxIdleTime time.Duration `env:"CONN_MAX_IDLE_TIME" default:"30m"`
	// ConnectTimeout limits each new connection and the first ping in Open.
	ConnectTimeout time.Duration `env:"CONNECT_TIMEOUT" default:"5s"`
}

// OpenOption configures [Open].
type OpenOption func(*openOptions)

type openOptions struct {
	openDB func(driver.Connector) *sql.DB
}

// WithOpenDB builds the pool with openDB instead of [sql.OpenDB], for
// example to trace every query with otelsql:
//
//	tp := otelkit.ChildSpansOnly(otel.GetTracerProvider())
//	db, err := mysql.Open(ctx, cfg.MySQL, mysql.WithOpenDB(func(c driver.Connector) *sql.DB {
//		return otelsql.OpenDB(c, otelsql.WithTracerProvider(tp), otelsql.WithAttributes(semconv.DBSystemNameMySQL))
//	}))
//
// The pool settings from cfg are applied to the pool it returns.
func WithOpenDB(openDB func(driver.Connector) *sql.DB) OpenOption {
	return func(o *openOptions) { o.openDB = openDB }
}

// Open parses cfg.DSN, opens a pool and pings the server, so a wrong DSN or
// a database that is down fails here and not on the first request.
//
// Open always sets parseTime=true, so DATETIME and TIMESTAMP columns scan
// into time.Time (what sqlc generates). Zero values in cfg keep the
// database/sql defaults. Close the pool on shutdown.
func Open(ctx context.Context, cfg Config, opts ...OpenOption) (*sql.DB, error) {
	o := openOptions{openDB: sql.OpenDB}
	for _, opt := range opts {
		opt(&o)
	}
	dc, err := mysqldrv.ParseDSN(cfg.DSN)
	if err != nil {
		return nil, fmt.Errorf("mysql: parse dsn: %w", err)
	}
	dc.ParseTime = true
	if cfg.ConnectTimeout > 0 {
		dc.Timeout = cfg.ConnectTimeout
	}
	conn, err := mysqldrv.NewConnector(dc)
	if err != nil {
		return nil, fmt.Errorf("mysql: connector: %w", err)
	}
	db := o.openDB(conn)
	if cfg.MaxOpenConns > 0 {
		db.SetMaxOpenConns(cfg.MaxOpenConns)
	}
	if cfg.MaxIdleConns > 0 {
		db.SetMaxIdleConns(cfg.MaxIdleConns)
	}
	if cfg.ConnMaxLifetime > 0 {
		db.SetConnMaxLifetime(cfg.ConnMaxLifetime)
	}
	if cfg.ConnMaxIdleTime > 0 {
		db.SetConnMaxIdleTime(cfg.ConnMaxIdleTime)
	}
	pingCtx := ctx
	if cfg.ConnectTimeout > 0 {
		var cancel context.CancelFunc
		pingCtx, cancel = context.WithTimeout(ctx, cfg.ConnectTimeout)
		defer cancel()
	}
	if err := db.PingContext(pingCtx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("mysql: ping: %w", err)
	}
	return db, nil
}

// Check returns a health check that pings db.
func Check(db *sql.DB) health.CheckFunc {
	return db.PingContext
}
