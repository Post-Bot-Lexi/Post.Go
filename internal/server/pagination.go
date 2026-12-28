package server

import (
	"context"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

// Return the count and the visible page in one round trip. Project inside
// the page branch so the count does not materialize draft media or seasons.
func readPage[T any](ctx context.Context, col *mongo.Collection, filter M, order bson.D, fields M, skip, size int64) ([]T, int64, error) {
	pipeline := mongo.Pipeline{
		{{Key: "$match", Value: filter}},
		{{Key: "$sort", Value: order}},
		{{Key: "$facet", Value: M{
			"rows":  bson.A{M{"$skip": skip}, M{"$limit": size}, M{"$project": fields}},
			"total": bson.A{M{"$count": "n"}},
		}}},
	}
	cur, err := col.Aggregate(ctx, pipeline)
	if err != nil {
		return nil, 0, err
	}
	defer cur.Close(ctx)
	if !cur.Next(ctx) {
		return nil, 0, cur.Err()
	}
	var result struct {
		Rows  []T
		Total []struct{ N int64 }
	}
	if err = cur.Decode(&result); err != nil {
		return nil, 0, err
	}
	var count int64
	if len(result.Total) > 0 {
		count = result.Total[0].N
	}
	return result.Rows, count, nil
}
