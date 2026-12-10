package mongo

import (
	"context"
	"errors"

	driver "go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/AndreeJait/go-corekit/errs"
)

// Collection is a typed view of a collection: documents decode into T.
// Errors carry an [errs.Kind], so handlers map them to HTTP statuses:
//
//   - no matching document: errs.NotFound (and still driver's ErrNoDocuments)
//   - duplicate key: errs.Conflict
//
// Use [Collection.Coll] for anything the helpers don't cover.
type Collection[T any] struct {
	c *driver.Collection
}

// NewCollection returns a typed view of c.
func NewCollection[T any](c *driver.Collection) *Collection[T] {
	return &Collection[T]{c: c}
}

// Coll returns the underlying driver collection.
func (c *Collection[T]) Coll() *driver.Collection { return c.c }

// FindOne returns the first document matching filter.
func (c *Collection[T]) FindOne(ctx context.Context, filter any, opts ...options.Lister[options.FindOneOptions]) (T, error) {
	var doc T
	err := c.c.FindOne(ctx, filter, opts...).Decode(&doc)
	return doc, c.wrap(err)
}

// Find returns all documents matching filter. Use options to limit and sort;
// for large results use Coll().Find and iterate the cursor.
func (c *Collection[T]) Find(ctx context.Context, filter any, opts ...options.Lister[options.FindOptions]) ([]T, error) {
	cur, err := c.c.Find(ctx, filter, opts...)
	if err != nil {
		return nil, c.wrap(err)
	}
	docs := []T{}
	if err := cur.All(ctx, &docs); err != nil {
		return nil, c.wrap(err)
	}
	return docs, nil
}

// Insert inserts doc and returns its _id.
func (c *Collection[T]) Insert(ctx context.Context, doc T) (any, error) {
	res, err := c.c.InsertOne(ctx, doc)
	if err != nil {
		return nil, c.wrap(err)
	}
	return res.InsertedID, nil
}

// Replace replaces the first document matching filter with doc.
// It returns an errs.NotFound error if nothing matched.
func (c *Collection[T]) Replace(ctx context.Context, filter any, doc T) error {
	res, err := c.c.ReplaceOne(ctx, filter, doc)
	if err != nil {
		return c.wrap(err)
	}
	if res.MatchedCount == 0 {
		return c.wrap(driver.ErrNoDocuments)
	}
	return nil
}

// Delete deletes the first document matching filter.
// It returns an errs.NotFound error if nothing matched.
func (c *Collection[T]) Delete(ctx context.Context, filter any) error {
	res, err := c.c.DeleteOne(ctx, filter)
	if err != nil {
		return c.wrap(err)
	}
	if res.DeletedCount == 0 {
		return c.wrap(driver.ErrNoDocuments)
	}
	return nil
}

// Count returns the number of documents matching filter.
func (c *Collection[T]) Count(ctx context.Context, filter any) (int64, error) {
	n, err := c.c.CountDocuments(ctx, filter)
	return n, c.wrap(err)
}

func (c *Collection[T]) wrap(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, driver.ErrNoDocuments):
		return errs.Wrap(err, errs.NotFound, c.c.Name()+": not found")
	case driver.IsDuplicateKeyError(err):
		return errs.Wrap(err, errs.Conflict, c.c.Name()+": already exists")
	default:
		return err
	}
}
