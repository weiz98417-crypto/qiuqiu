package matchstate

import "fmt"

func validateLegacyFactMutation(event MatchEvent) error {
	if event.FormalOutcome != nil {
		return fmt.Errorf("%w: 完整事件的正式结果须从完整事件修订，不能单独确认、撤销、更正或对账", ErrInvalid)
	}
	return nil
}

func nextFactMutationSequence(input FactLedgerProjectInput) int64 {
	version := input.MatchFactVersion
	for _, event := range input.Events {
		if event.RecordedSequence > version {
			version = event.RecordedSequence
		}
	}
	return version + 1
}

func (s *Store) factCommandInputLocked(matchID string) FactLedgerProjectInput {
	return FactLedgerProjectInput{
		MatchFactVersion: compositionVersion(s.events[matchID], s.composerLocked(matchID)),
		MatchID:          matchID, Events: s.events[matchID], Config: s.configs[matchID], Clock: s.clocks[matchID], Now: s.now(),
	}
}

func (s *Store) rememberFactMutationVersionLocked(matchID string, events []MatchEvent, version int64) {
	state := s.composerLocked(matchID)
	if version > state.Version {
		state.Version = version
	}
	if version > s.nextID {
		s.nextID = version
	}
	for _, event := range events {
		if event.RecordedSequence > s.nextID {
			s.nextID = event.RecordedSequence
		}
	}
}
