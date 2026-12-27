package server

import "context"

// Access depends only on the deployment's configured owner IDs.
func (s *Server) canPost(_ context.Context, uid int64) bool {
	return uid > 0 && s.Owners[uid]
}

func (s *Server) postDefaults(ctx context.Context, uid int64) ([]M, error) {
	if !s.Owners[uid] {
		return []M{}, nil
	}
	return s.defaults(ctx)
}
