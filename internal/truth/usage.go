// Store footprint (OP-CHANNEL-SPEC §3.2): the operator surface must
// report USED vs RESERVED, never a raw directory size — badger
// preallocates, so an empty store already occupies ~161MB on disk.
// USED is badger's logical size; RESERVED is the data dir's file
// bytes (measured by the caller, who knows the path).
package truth

// LogicalSize reports the bytes the store logically holds (LSM trees
// plus value log), excluding preallocated and unreclaimed space.
func (s *Store) LogicalSize() int64 {
	lsm, vlog := s.db.Size()
	return lsm + vlog
}
