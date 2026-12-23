package notes

import (
	"context"
	"time"

	"github.com/banorton/gote/internal/index"
	"github.com/banorton/gote/internal/ops"
)

// PutReq carries bytes, not text: JSON strings would mangle invalid UTF-8.
type PutReq struct {
	ID   string `json:"id"`
	Data []byte `json:"data"`
	// Create writes a new file. Otherwise the note must still hash to Sum
	// (index.Hash of the content the caller read).
	Create bool   `json:"create"`
	Sum    string `json:"sum"`
	// Purge scrubs the previous content from the database file.
	Purge bool `json:"purge"`
}

type PutResp struct {
	ID   string `json:"id"`
	Path string `json:"path"`
	// Warning says the note was written but old content may survive in the index.
	Warning string `json:"warning,omitempty"`
}

func putOp(ctx context.Context, env *ops.Env, r PutReq) (PutResp, error) {
	if err := checkID(r.ID); err != nil {
		return PutResp{}, err
	}
	p := abs(env, r.ID)
	resp := PutResp{ID: r.ID, Path: p}
	if r.Create {
		if err := createExclusive(p, r.Data); err != nil {
			return PutResp{}, err
		}
		return resp, reindex(env, r.ID)
	}
	cur, mt, err := readFile(p)
	if err != nil {
		return PutResp{}, err
	}
	if index.Hash(cur) != r.Sum {
		return PutResp{}, ops.Errorf(ops.CodeConflict, "%s was modified since it was read", p)
	}
	var stale []string
	if r.Purge {
		if stale, err = column(ctx, env, `SELECT DISTINCT hash FROM chunks WHERE note_id=?
			AND hash NOT IN (SELECT hash FROM chunks WHERE note_id<>?)`, r.ID, r.ID); err != nil {
			return PutResp{}, err
		}
	}
	if err := writeChecked(p, r.Data, mt, cur); err != nil {
		return PutResp{}, err
	}
	if err := reindex(env, r.ID); err != nil {
		return PutResp{}, err
	}
	if r.Purge {
		if err := purge(ctx, env, stale); err != nil {
			resp.Warning = err.Error()
		}
	}
	return resp, nil
}

// purge removes deleted text that SQLite keeps after a row is gone: old
// full-text segments, free pages and WAL frames.
func purge(ctx context.Context, env *ops.Env, embeddings []string) error {
	db := env.Store.DB
	for _, h := range embeddings {
		if _, err := db.ExecContext(ctx, "DELETE FROM embeddings WHERE hash=?", h); err != nil {
			return dbErr("purge embeddings", err)
		}
	}
	for _, q := range []string{"INSERT INTO notes_fts(notes_fts) VALUES('optimize')", "VACUUM"} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			return dbErr("purge index", err)
		}
	}
	for range 20 {
		var busy, log, done int
		if err := db.QueryRowContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &log, &done); err != nil {
			return dbErr("purge index", err)
		}
		if busy == 0 {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return ops.Errorf(ops.CodeInternal, "purge index: the database stayed in use, so its write-ahead log may still hold old text")
}

func init() { ops.Handle("notes.put", putOp) }
