package mongo_test

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	tcmongo "github.com/testcontainers/testcontainers-go/modules/mongodb"
	"go.mongodb.org/mongo-driver/v2/bson"
	driver "go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/AndreeJait/go-corekit/errs"
	"github.com/AndreeJait/go-corekit/mongo"
)

var (
	uri    string         // of the test replica set, started once in TestMain
	client *driver.Client // connected to it
)

func TestMain(m *testing.M) {
	flag.Parse()
	if testing.Short() {
		log.Print("-short: skipping integration tests (they need Docker)")
		os.Exit(0)
	}
	ctx := context.Background()
	c, err := tcmongo.Run(ctx, "mongo:7", tcmongo.WithReplicaSet("rs0"))
	if err != nil {
		log.Fatalf("start mongo: %v", err)
	}
	if uri, err = c.ConnectionString(ctx); err != nil {
		log.Fatal(err)
	}
	if client, err = mongo.Open(ctx, mongo.Config{URI: uri, ConnectTimeout: 10 * time.Second}); err != nil {
		log.Fatal(err)
	}
	code := m.Run()
	_ = client.Disconnect(ctx)
	_ = testcontainers.TerminateContainer(c)
	os.Exit(code)
}

type order struct {
	ID    string `bson:"_id"`
	Total int    `bson:"total"`
}

// coll returns a typed collection named after the test, created up front:
// MongoDB 7 can create collections inside transactions, but creating them
// first keeps the tests independent of that.
func coll(t *testing.T) *mongo.Collection[order] {
	t.Helper()
	db := client.Database("test")
	name := strings.ReplaceAll(t.Name(), "/", "_")
	if err := db.CreateCollection(t.Context(), name); err != nil {
		t.Fatal(err)
	}
	return mongo.NewCollection[order](db.Collection(name))
}

func ids(t *testing.T, c *mongo.Collection[order]) string {
	t.Helper()
	docs, err := c.Find(t.Context(), bson.D{}, options.Find().SetSort(bson.D{{Key: "_id", Value: 1}}))
	if err != nil {
		t.Fatal(err)
	}
	var s []string
	for _, d := range docs {
		s = append(s, d.ID)
	}
	return strings.Join(s, ",")
}

func TestCommit(t *testing.T) {
	t.Parallel()
	c, txm := coll(t), mongo.NewTxManager(client)
	err := txm.WithinTx(t.Context(), func(ctx context.Context) error {
		if !txm.InTx(ctx) {
			t.Error("no tx in ctx")
		}
		if _, err := c.Insert(ctx, order{ID: "a"}); err != nil {
			return err
		}
		_, err := c.Insert(ctx, order{ID: "b"})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(t, c); got != "a,b" {
		t.Fatalf("ids = %q, want a,b", got)
	}
}

func TestErrorAborts(t *testing.T) {
	t.Parallel()
	c, txm := coll(t), mongo.NewTxManager(client)
	boom := errors.New("boom")
	err := txm.WithinTx(t.Context(), func(ctx context.Context) error {
		if _, err := c.Insert(ctx, order{ID: "a"}); err != nil {
			return err
		}
		if got := ids(t, c); got != "" {
			t.Errorf("write visible outside tx before commit: %q", got)
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want boom", err)
	}
	if got := ids(t, c); got != "" {
		t.Fatalf("ids = %q, want none", got)
	}
}

func TestPanicAborts(t *testing.T) {
	t.Parallel()
	c, txm := coll(t), mongo.NewTxManager(client)
	func() {
		defer func() {
			if r := recover(); r != "oops" {
				t.Fatalf("recover = %v, want oops", r)
			}
		}()
		_ = txm.WithinTx(t.Context(), func(ctx context.Context) error {
			_, _ = c.Insert(ctx, order{ID: "a"})
			panic("oops")
		})
	}()
	if got := ids(t, c); got != "" {
		t.Fatalf("ids = %q, want none", got)
	}
}

func TestNestedJoinsOuter(t *testing.T) {
	t.Parallel()
	c, txm := coll(t), mongo.NewTxManager(client)
	boom := errors.New("boom")
	err := txm.WithinTx(t.Context(), func(ctx context.Context) error {
		err := txm.WithinTx(ctx, func(ctx context.Context) error {
			_, err := c.Insert(ctx, order{ID: "inner"})
			return err
		})
		if err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want boom", err)
	}
	if got := ids(t, c); got != "" {
		t.Fatalf("ids = %q, want none", got)
	}
}

func TestCollectionErrors(t *testing.T) {
	t.Parallel()
	c := coll(t)
	ctx := t.Context()
	if _, err := c.Insert(ctx, order{ID: "a", Total: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Insert(ctx, order{ID: "a"}); !errors.Is(err, errs.Conflict) {
		t.Fatalf("duplicate insert: err = %v, want errs.Conflict", err)
	}
	_, err := c.FindOne(ctx, bson.D{{Key: "_id", Value: "missing"}})
	if !errors.Is(err, errs.NotFound) || !errors.Is(err, driver.ErrNoDocuments) {
		t.Fatalf("FindOne missing: err = %v, want errs.NotFound wrapping ErrNoDocuments", err)
	}
	if err := c.Replace(ctx, bson.D{{Key: "_id", Value: "missing"}}, order{ID: "missing"}); !errors.Is(err, errs.NotFound) {
		t.Fatalf("Replace missing: err = %v, want errs.NotFound", err)
	}
	if err := c.Delete(ctx, bson.D{{Key: "_id", Value: "missing"}}); !errors.Is(err, errs.NotFound) {
		t.Fatalf("Delete missing: err = %v, want errs.NotFound", err)
	}
}

func TestCollectionCRUD(t *testing.T) {
	t.Parallel()
	c := coll(t)
	ctx := t.Context()
	id, err := c.Insert(ctx, order{ID: "a", Total: 1})
	if err != nil || id != "a" {
		t.Fatalf("Insert = %v, %v", id, err)
	}
	if err := c.Replace(ctx, bson.D{{Key: "_id", Value: "a"}}, order{ID: "a", Total: 2}); err != nil {
		t.Fatal(err)
	}
	got, err := c.FindOne(ctx, bson.D{{Key: "_id", Value: "a"}})
	if err != nil || got.Total != 2 {
		t.Fatalf("FindOne = %+v, %v", got, err)
	}
	if n, err := c.Count(ctx, bson.D{}); err != nil || n != 1 {
		t.Fatalf("Count = %d, %v", n, err)
	}
	if err := c.Delete(ctx, bson.D{{Key: "_id", Value: "a"}}); err != nil {
		t.Fatal(err)
	}
	if docs, err := c.Find(ctx, bson.D{}); err != nil || docs == nil || len(docs) != 0 {
		t.Fatalf("Find after delete = %v, %v; want empty non-nil slice", docs, err)
	}
	if c.Coll() == nil {
		t.Fatal("Coll() is nil")
	}
}

func TestIsTransient(t *testing.T) {
	if mongo.IsTransient(errors.New("x")) || mongo.IsTransient(nil) {
		t.Fatal("plain error reported transient")
	}
	err := driver.CommandError{Labels: []string{"TransientTransactionError"}}
	if !mongo.IsTransient(fmt.Errorf("wrapped: %w", err)) {
		t.Fatal("labelled error not reported transient")
	}
}

func TestOpenAndCheck(t *testing.T) {
	t.Parallel()
	if err := mongo.Check(client)(t.Context()); err != nil {
		t.Fatalf("Check: %v", err)
	}
	_, err := mongo.Open(t.Context(), mongo.Config{URI: "mongodb://127.0.0.1:1/?connect=direct", ConnectTimeout: time.Second})
	if err == nil || !strings.HasPrefix(err.Error(), "mongo: ping") {
		t.Fatalf("unreachable: err = %v, want mongo: ping", err)
	}
	_, err = mongo.Open(t.Context(), mongo.Config{URI: "http://nope"})
	if err == nil || !strings.HasPrefix(err.Error(), "mongo: connect") {
		t.Fatalf("bad uri: err = %v, want mongo: connect", err)
	}
}

func Example() {
	ctx := context.Background()
	client, err := mongo.Open(ctx, mongo.Config{URI: os.Getenv("MONGO_URI")})
	if err != nil {
		log.Fatal(err)
	}
	defer func() { _ = client.Disconnect(ctx) }()

	type Order struct {
		ID    string `bson:"_id"`
		Total int    `bson:"total"`
	}
	orders := mongo.NewCollection[Order](client.Database("shop").Collection("orders"))
	txm := mongo.NewTxManager(client)

	err = txm.WithinTx(ctx, func(ctx context.Context) error {
		_, err := orders.Insert(ctx, Order{ID: "o-1", Total: 42}) // ctx carries the session
		return err
	})
	fmt.Println(err)
}
