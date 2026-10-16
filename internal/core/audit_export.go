package core

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"io"
	"time"
)

const auditExportBatch = 500

// ExportAudit streams matching audit rows to w in csv or jsonl format without
// loading the full result set into memory.
func (s *Service) ExportAudit(ctx context.Context, f AuditFilter, format string, w io.Writer, onChunk func() error) error {
	f.Cursor = 0
	if format == "csv" {
		cw := csv.NewWriter(w)
		if err := cw.Write([]string{"at", "actor", "actor_kind", "action", "target", "outcome", "ip", "correlation_id", "meta"}); err != nil {
			return err
		}
		for {
			if onChunk != nil {
				if err := onChunk(); err != nil {
					return err
				}
			}
			batch := f
			batch.Limit = auditExportBatch
			items, next, err := s.listAuditRows(ctx, batch)
			if err != nil {
				return err
			}
			for _, e := range items {
				meta := ""
				if len(e.Meta) > 0 {
					b, _ := json.Marshal(e.Meta)
					meta = string(b)
				}
				outcome := e.Outcome
				if outcome == "" {
					outcome = "ok"
				}
				row := []string{
					e.At.Format(time.RFC3339Nano),
					e.Actor,
					e.ActorKind,
					e.Action,
					e.Target,
					outcome,
					ptrStr(e.IP),
					ptrStr(e.CorrelationID),
					meta,
				}
				if err := cw.Write(row); err != nil {
					return err
				}
			}
			cw.Flush()
			if err := cw.Error(); err != nil {
				return err
			}
			if next == 0 {
				return nil
			}
			f.Cursor = next
		}
	}
	// jsonl
	enc := json.NewEncoder(w)
	for {
		if onChunk != nil {
			if err := onChunk(); err != nil {
				return err
			}
		}
		batch := f
		batch.Limit = auditExportBatch
		items, next, err := s.listAuditRows(ctx, batch)
		if err != nil {
			return err
		}
		for _, e := range items {
			if err := enc.Encode(e); err != nil {
				return err
			}
		}
		if next == 0 {
			return nil
		}
		f.Cursor = next
	}
}

func ptrStr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
