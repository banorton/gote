package server

import (
	"context"

	"github.com/banorton/gote/internal/gitsync"
)

// startSync runs background commit-and-push; the returned func stops it and
// must run before the store is released.
func (s *Server) startSync(ctx context.Context) func() {
	return gitsync.StartBackground(ctx, s.env, s.log.Printf)
}
