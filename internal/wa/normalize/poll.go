package normalize

import (
	"crypto/sha256"
	"encoding/base64"
	"time"

	"github.com/benalexb/zappaz-go/internal/pgtext"
	"github.com/benalexb/zappaz-go/internal/wa/jidutil"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waWeb"
)

// NormalizePoll reads the first poll creation, v1 then v2 then v3.
func NormalizePoll(m *waE2E.Message) *Poll {
	if m == nil {
		return nil
	}
	poll := m.PollCreationMessage
	if poll == nil {
		poll = m.PollCreationMessageV2
	}
	if poll == nil {
		poll = m.PollCreationMessageV3
	}
	if poll == nil {
		return nil
	}
	out := &Poll{
		Name:    deref(poll.Name),
		Options: []PollOption{},
		Votes:   []PollVote{},
	}
	if poll.SelectableOptionsCount != nil {
		out.SelectableOptionsCount = *poll.SelectableOptionsCount
	}
	for _, option := range poll.Options {
		name := ""
		if option != nil {
			name = deref(option.OptionName)
		}
		sum := sha256.Sum256([]byte(name))
		out.Options = append(out.Options, PollOption{
			Name: name,
			Hash: base64.StdEncoding.EncodeToString(sum[:]),
		})
	}
	return out
}

// NormalizePollVotes decodes history poll updates. A missing voter or vote is skipped, and so is a voter
// whose ID PostgreSQL cannot store.
func NormalizePollVotes(updates []*waWeb.PollUpdate, ownJID string) []PollVote {
	var votes []PollVote
	for _, update := range updates {
		if update == nil || update.Vote == nil || update.PollUpdateMessageKey == nil {
			continue
		}
		key := update.PollUpdateMessageKey
		voter := ""
		if key.GetFromMe() {
			voter = ownJID
		} else if participant := jidutil.NormalizedUser(key.GetParticipant()); participant != "" {
			voter = participant
		} else {
			voter = deref(key.RemoteJID)
		}
		if voter == "" || !pgtext.Valid(voter) { // cleaned, it could become the ID of another voter
			continue
		}
		selected := make([]string, 0, len(update.Vote.SelectedOptions))
		for _, option := range update.Vote.SelectedOptions {
			selected = append(selected, base64.StdEncoding.EncodeToString(option))
		}
		votes = append(votes, PollVote{
			VoterID:         voter,
			FromMe:          key.GetFromMe(),
			SelectedOptions: selected,
			Timestamp:       timestampMillis(update.SenderTimestampMS),
		})
	}
	return votes
}

// ApplyPollVotes keeps one current vote per voter. The first time a voter is
// seen fixes their position. An older timestamp does not replace a newer one.
func ApplyPollVotes(poll Poll, updates []PollVote) Poll {
	order := make([]string, 0, len(poll.Votes)+len(updates))
	current := map[string]PollVote{}
	for _, vote := range poll.Votes {
		if _, ok := current[vote.VoterID]; !ok {
			order = append(order, vote.VoterID)
		}
		current[vote.VoterID] = vote
	}
	for _, vote := range updates {
		previous, ok := current[vote.VoterID]
		if ok && previous.Timestamp != nil && (vote.Timestamp == nil || *previous.Timestamp > *vote.Timestamp) {
			continue
		}
		if !ok {
			order = append(order, vote.VoterID)
		}
		current[vote.VoterID] = vote
	}
	votes := make([]PollVote, 0, len(order))
	for _, id := range order {
		votes = append(votes, current[id])
	}
	options := make([]PollOption, len(poll.Options))
	for i, option := range poll.Options {
		option.Votes = 0
		for _, vote := range votes {
			for _, selected := range vote.SelectedOptions {
				if selected == option.Hash {
					option.Votes++
					break
				}
			}
		}
		options[i] = option
	}
	poll.Votes = votes
	poll.Options = options
	return poll
}

func timestampMillis(ms *int64) *string {
	if ms == nil || *ms <= 0 {
		return nil
	}
	formatted := time.UnixMilli(*ms).UTC().Format(timeLayout)
	return &formatted
}
