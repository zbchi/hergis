package cases

import "time"

// SetActionProgress records the user's own completion check. It does not
// change a risk assessment or infer that an account or payment is safe.
func (s *Store) SetActionProgress(caseID, actionID string, completed bool) (Case, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	item, ok := s.data.Cases[caseID]
	if !ok {
		return Case{}, ErrNotFound
	}
	previous := item
	progress := make(map[string]time.Time, len(item.ActionProgress)+1)
	for id, at := range item.ActionProgress {
		progress[id] = at
	}
	if completed {
		if _, exists := progress[actionID]; !exists {
			progress[actionID] = time.Now().UTC()
		}
	} else {
		delete(progress, actionID)
	}
	item.ActionProgress = progress
	item.UpdatedAt = time.Now().UTC()
	s.data.Cases[caseID] = item
	if err := s.saveLocked(caseID); err != nil {
		s.data.Cases[caseID] = previous
		return Case{}, err
	}
	return item, nil
}
