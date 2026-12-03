package operator

import "engram/internal/rpc"

// View maps one domain record onto the channel's published record
// shape. It is the ONLY mapping: the daemon's reads and the CLI's
// recall JSON both call it, so a field cannot drift between the two
// surfaces (SPEC 5: one reader, two skins). DerivedFrom stays behind:
// lineage is a service-layer concern, not an operator fact view.
func View(r rpc.Record) RecordView {
	return RecordView{
		ID:             r.ID,
		Subject:        r.Subject,
		Predicate:      r.Predicate,
		Object:         r.Object,
		ACL:            string(r.ACL),
		Status:         string(r.Status),
		Type:           string(r.Type),
		BaseConfidence: r.BaseConfidence,
		ValidFrom:      r.ValidTime.From,
		ValidTo:        r.ValidTime.To,
		TxnFrom:        r.Txn.From,
		TxnTo:          r.Txn.To,
		Source:         r.Provenance.Source,
		Session:        r.Provenance.Session,
		Payload:        r.Payload,
	}
}
