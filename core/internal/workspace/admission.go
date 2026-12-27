package workspace

import "context"

// Only short, local operations on this authenticated workspace may use the
// reserve. The operation itself repeats ownership and state checks at use.
func (s *Space) AuthorizeControl(ctx context.Context, r Request) error {
	if !r.Control() || s.ctx.Err() != nil || ctx.Err() != nil {
		return Denied
	}
	if r.Path != "" || r.Dest != "" || r.Version != "" || r.Token != "" || r.Query != "" || r.Clipboard != "" || r.Mode != "" || r.Size != 0 || r.Offset != 0 || len(r.Layout) != 0 && string(r.Layout) != "null" || r.Cols != 0 || r.Rows != 0 || r.Docker != nil || r.Git != nil || r.TransferID != "" {
		return Invalid
	}
	if r.Action == "tunnel" {
		if r.Transfer != nil {
			return Invalid
		}
		g := *r.Tunnel
		if g == (TunnelRequest{Op: "list"}) {
			return nil
		}
		if g != (TunnelRequest{Op: "stop", ID: g.ID, Confirm: true}) || !legacyID.MatchString(g.ID) {
			return Invalid
		}
		s.tunnelMu.Lock()
		owned := s.tunnels[g.ID] != nil
		s.tunnelMu.Unlock()
		if !owned {
			return Denied
		}
		return nil
	}
	if r.Tunnel != nil {
		return Invalid
	}
	g := *r.Transfer
	switch g.Op {
	case "list":
		if g == (TransferRequest{Op: "list"}) {
			return nil
		}
	case "configure":
		if g == (TransferRequest{Op: "configure", Parallel: g.Parallel}) && g.Parallel >= 1 && g.Parallel <= 4 {
			return nil
		}
	case "cancel", "skip", "forget":
		if g != (TransferRequest{Op: g.Op, ID: g.ID}) || !legacyID.MatchString(g.ID) {
			return Invalid
		}
		var found int
		if s.db == nil || s.db.QueryRowContext(ctx, "SELECT 1 FROM transfer_tasks WHERE scope=? AND instance=? AND id=?", s.scope, s.transferInstance, g.ID).Scan(&found) != nil {
			return Denied
		}
		return nil
	}
	return Invalid
}
