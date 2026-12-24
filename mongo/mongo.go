// Package mongo connects to MongoDB with the official v2 driver, implements
// the [sqldb.TxManager] port with sessions, and adds a small typed
// collection helper.
//
//	client, err := mongo.Open(ctx, cfg.Mongo)
//	if err != nil {
//		return err
//	}
//	defer client.Disconnect(context.Background())
//
//	db := client.Database(cfg.Mongo.Database)
//	orders := mongo.NewCollection[Order](db.Collection("orders"))
//	txm := mongo.NewTxManager(client) // needs a replica set or sharded cluster
//	checks.Add("mongo", mongo.Check(client))
package mongo

import (
	"context"
	"fmt"
	"time"

	driver "go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.mongodb.org/mongo-driver/v2/mongo/readpref"

	"github.com/AndreeJait/go-corekit/health"
)

// Config is the client configuration. It has env tags for the config
// package:
//
//	type Config struct {
//		Mongo mongo.Config `envPrefix:"MONGO_"` // MONGO_URI, MONGO_DATABASE, ...
//	}
type Config struct {
	// URI is a connection string, e.g. mongodb://localhost:27017/?replicaSet=rs0.
	URI string `env:"URI" required:"true"`
	// Database is the database name the service uses. Open does not use it;
	// it is here so the service's config has one place for it.
	Database string `env:"DATABASE"`
	// MaxPoolSize is the largest number of connections per server.
	MaxPoolSize uint64 `env:"MAX_POOL_SIZE" default:"100"`
	// ConnectTimeout limits each new connection, server selection and the
	// first ping in Open.
	ConnectTimeout time.Duration `env:"CONNECT_TIMEOUT" default:"5s"`
}

// Open creates a client from cfg and pings the primary, so a wrong URI or a
// server that is down fails here and not on the first request. Zero values
// in cfg keep the driver's defaults. Disconnect the client on shutdown.
// Pass [WithTracing] to trace commands.
func Open(ctx context.Context, cfg Config, openOpts ...OpenOption) (*driver.Client, error) {
	opts := options.Client().ApplyURI(cfg.URI)
	for _, o := range openOpts {
		o(opts)
	}
	if cfg.MaxPoolSize > 0 {
		opts.SetMaxPoolSize(cfg.MaxPoolSize)
	}
	if cfg.ConnectTimeout > 0 {
		opts.SetConnectTimeout(cfg.ConnectTimeout).SetServerSelectionTimeout(cfg.ConnectTimeout)
	}
	client, err := driver.Connect(opts)
	if err != nil {
		return nil, fmt.Errorf("mongo: connect: %w", err)
	}
	if err := client.Ping(ctx, readpref.Primary()); err != nil {
		_ = client.Disconnect(context.WithoutCancel(ctx))
		return nil, fmt.Errorf("mongo: ping: %w", err)
	}
	return client, nil
}

// Check returns a health check that pings the primary.
func Check(client *driver.Client) health.CheckFunc {
	return func(ctx context.Context) error { return client.Ping(ctx, readpref.Primary()) }
}
