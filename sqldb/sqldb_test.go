package sqldb_test

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"

	"github.com/AndreeJait/go-corekit/sqldb"
)

// fakeDriver records begin/commit/rollback and the statements run.
type fakeDriver struct {
	mu  sync.Mutex
	log []string
}

func (d *fakeDriver) add(s string) { d.mu.Lock(); d.log = append(d.log, s); d.mu.Unlock() }

func (d *fakeDriver) String() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return strings.Join(d.log, ",")
}

func (d *fakeDriver) Open(string) (driver.Conn, error) { return &fakeConn{d}, nil }

type fakeConn struct{ d *fakeDriver }

func (c *fakeConn) Prepare(q string) (driver.Stmt, error) { return &fakeStmt{c.d, q}, nil }
func (c *fakeConn) Close() error                          { return nil }
func (c *fakeConn) Begin() (driver.Tx, error)             { c.d.add("begin"); return &fakeTx{c.d}, nil }

type fakeTx struct{ d *fakeDriver }

func (t *fakeTx) Commit() error   { t.d.add("commit"); return nil }
func (t *fakeTx) Rollback() error { t.d.add("rollback"); return nil }

type fakeStmt struct {
	d *fakeDriver
	q string
}

func (s *fakeStmt) Close() error  { return nil }
func (s *fakeStmt) NumInput() int { return -1 }
func (s *fakeStmt) Exec([]driver.Value) (driver.Result, error) {
	s.d.add(s.q)
	return driver.RowsAffected(1), nil
}
func (s *fakeStmt) Query([]driver.Value) (driver.Rows, error) { s.d.add(s.q); return emptyRows{}, nil }

type emptyRows struct{}

func (emptyRows) Columns() []string         { return nil }
func (emptyRows) Close() error              { return nil }
func (emptyRows) Next([]driver.Value) error { return io.EOF }

var drivers sync.Map

func open(t *testing.T) (*sql.DB, *fakeDriver) {
	t.Helper()
	d := &fakeDriver{}
	name := "fake-" + t.Name()
	if _, loaded := drivers.LoadOrStore(name, d); !loaded {
		sql.Register(name, d)
	}
	v, _ := drivers.Load(name)
	d = v.(*fakeDriver)
	db, err := sql.Open(name, "")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	return db, d
}

func exec(ctx context.Context, m *sqldb.Manager, q string) error {
	_, err := m.DB(ctx).ExecContext(ctx, q)
	return err
}

func TestCommit(t *testing.T) {
	db, d := open(t)
	m := sqldb.NewManager(db)
	err := m.WithinTx(context.Background(), func(ctx context.Context) error {
		if !m.InTx(ctx) {
			t.Error("no tx in ctx")
		}
		return exec(ctx, m, "insert")
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := d.String(); got != "begin,insert,commit" {
		t.Fatal(got)
	}
}

func TestErrorRollsBack(t *testing.T) {
	db, d := open(t)
	m := sqldb.NewManager(db)
	boom := errors.New("boom")
	err := m.WithinTx(context.Background(), func(ctx context.Context) error {
		_ = exec(ctx, m, "insert")
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatal(err)
	}
	if got := d.String(); got != "begin,insert,rollback" {
		t.Fatal(got)
	}
}

func TestPanicRollsBackAndRepanics(t *testing.T) {
	db, d := open(t)
	m := sqldb.NewManager(db)
	func() {
		defer func() {
			if r := recover(); r != "oops" {
				t.Fatalf("recover = %v", r)
			}
		}()
		_ = m.WithinTx(context.Background(), func(context.Context) error { panic("oops") })
	}()
	if got := d.String(); got != "begin,rollback" {
		t.Fatal(got)
	}
}

func TestNestedReusesTx(t *testing.T) {
	db, d := open(t)
	m := sqldb.NewManager(db)
	err := m.WithinTx(context.Background(), func(ctx context.Context) error {
		if err := exec(ctx, m, "a"); err != nil {
			return err
		}
		return m.WithinTx(ctx, func(ctx context.Context) error { return exec(ctx, m, "b") })
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := d.String(); got != "begin,a,b,commit" {
		t.Fatal(got)
	}
}

func TestNestedErrorRollsBackOuter(t *testing.T) {
	db, d := open(t)
	m := sqldb.NewManager(db)
	boom := errors.New("boom")
	err := m.WithinTx(context.Background(), func(ctx context.Context) error {
		_ = exec(ctx, m, "a")
		return m.WithinTx(ctx, func(context.Context) error { return boom })
	})
	if !errors.Is(err, boom) {
		t.Fatal(err)
	}
	if got := d.String(); got != "begin,a,rollback" {
		t.Fatal(got)
	}
}

func TestOutsideTxUsesPool(t *testing.T) {
	db, d := open(t)
	m := sqldb.NewManager(db)
	if m.InTx(context.Background()) {
		t.Fatal("InTx outside tx")
	}
	if err := exec(context.Background(), m, "select"); err != nil {
		t.Fatal(err)
	}
	if got := d.String(); got != "select" {
		t.Fatal(got)
	}
}

func TestTxOfOtherManagerNotJoined(t *testing.T) {
	db1, _ := open(t)
	m1 := sqldb.NewManager(db1)
	m2 := sqldb.NewManager(db1, sqldb.WithTxOptions(&sql.TxOptions{}))
	_ = m1.WithinTx(context.Background(), func(ctx context.Context) error {
		if m2.InTx(ctx) {
			t.Error("m2 sees m1's tx")
		}
		return nil
	})
}

func Example() {
	db, _ := sql.Open("fake-example", "")
	defer db.Close()
	txm := sqldb.NewManager(db)

	createOrder := func(ctx context.Context) error {
		_, err := txm.DB(ctx).ExecContext(ctx, "INSERT INTO orders ...")
		return err
	}
	addOutboxEvent := func(ctx context.Context) error {
		_, err := txm.DB(ctx).ExecContext(ctx, "INSERT INTO outbox ...")
		return err
	}

	err := txm.WithinTx(context.Background(), func(ctx context.Context) error {
		if err := createOrder(ctx); err != nil {
			return err
		}
		return addOutboxEvent(ctx) // same transaction
	})
	fmt.Println(err)
	// Output:
	// <nil>
}

func init() { sql.Register("fake-example", &fakeDriver{}) }
