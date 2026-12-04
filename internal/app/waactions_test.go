package app

import (
	"strings"
	"testing"

	"github.com/benalexb/zappaz-go/internal/httpapi"
	"github.com/benalexb/zappaz-go/internal/wa"
	"go.mau.fi/whatsmeow"
)

func TestInviteCode(t *testing.T) {
	cases := []struct{ in, want string }{
		{in: "Ab_1", want: "Ab_1"},
		{in: "https://chat.whatsapp.com/Ab_1", want: "Ab_1"},
		{in: "https://chat.whatsapp.com/https://chat.whatsapp.com/Ab_1", want: "Ab_1"},
		{in: "", want: ""},
		{in: "https://chat.whatsapp.com/", want: ""},
		{in: "Ab_1/https://chat.whatsapp.com/nope", want: "Ab_1/https://chat.whatsapp.com/nope"},
	}
	for _, tc := range cases {
		if got := stripInviteCode(tc.in); got != tc.want {
			t.Errorf("stripInviteCode(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestActionAdapter(t *testing.T) {
	t.Run("participant", func(t *testing.T) {
		actions := []struct {
			in   string
			want whatsmeow.ParticipantChange
		}{
			{httpapi.ParticipantAdd, whatsmeow.ParticipantChangeAdd},
			{httpapi.ParticipantRemove, whatsmeow.ParticipantChangeRemove},
			{httpapi.ParticipantPromote, whatsmeow.ParticipantChangePromote},
			{httpapi.ParticipantDemote, whatsmeow.ParticipantChangeDemote},
		}
		for _, tc := range actions {
			got := participantChange(tc.in)
			if got != tc.want || string(got) != tc.in {
				t.Errorf("participantChange(%q) = %q, want %q", tc.in, got, tc.want)
			}
		}
		if participantResults(nil) != nil {
			t.Fatal("nil participant rows became a body")
		}
		rows := participantResults([]wa.GroupParticipantResult{
			{Status: "200", JID: "1@s.whatsapp.net"},
			{Status: "403", JID: "2@s.whatsapp.net"},
		})
		if len(rows) != 2 || rows[0].Status != "200" || rows[0].JID != "1@s.whatsapp.net" || rows[1].Status != "403" || rows[1].JID != "2@s.whatsapp.net" {
			t.Fatalf("participants %+v", rows)
		}
	})

	t.Run("about", func(t *testing.T) {
		if aboutEntries(nil) != nil {
			t.Fatal("nil about became a body")
		}
		setAt := "2020-01-01T00:00:00.000Z"
		rows := aboutEntries([]wa.About{{
			ID:     "5511999999999@s.whatsapp.net",
			Status: wa.AboutStatus{Status: "oi <a>", SetAt: &setAt},
		}})
		if len(rows) != 1 || rows[0].ID != "5511999999999@s.whatsapp.net" || rows[0].Status.Status != "oi <a>" || rows[0].Status.SetAt != nil {
			t.Fatalf("about %+v", rows)
		}
	})

	t.Run("empty description", func(t *testing.T) {
		if optionalText(nil) != "" {
			t.Fatal("nil description")
		}
		empty := ""
		if optionalText(&empty) != "" {
			t.Fatal("empty description")
		}
		text := "sala"
		if optionalText(&text) != "sala" {
			t.Fatal("description text")
		}
	})

	t.Run("nil message", func(t *testing.T) {
		if optionalText(nil) != "" {
			t.Fatal("nil message")
		}
		raw, err := messageJSON(nil)
		if err != nil {
			t.Fatal(err)
		}
		if string(raw) != "null" {
			t.Fatalf("nil map %s", raw)
		}
		raw, err = messageJSON(map[string]any{"text": "a <b> & c"})
		if err != nil {
			t.Fatal(err)
		}
		if string(raw) != `{"text":"a <b> & c"}` {
			t.Fatalf("message %s", raw)
		}
	})

	t.Run("group", func(t *testing.T) {
		owner := "1@s.whatsapp.net"
		phone := "5511888888888@s.whatsapp.net"
		admin := "admin"
		desc := "a <b> & c"
		var subjectTime int64 = 10
		var created int64 = 20
		var ephemeral uint32 = 86400
		src := groupJSON{
			ID: "120363@g.us", AddressingMode: "pn", Owner: &owner, Subject: "Team <A>",
			SubjectTime: &subjectTime, Size: 2, Creation: &created, Desc: &desc,
			Restrict: true, Announce: false, MemberAddMode: true, IsCommunity: false,
			Participants: []participantJSON{{
				ID: "2@s.whatsapp.net", PhoneNumber: &phone, Admin: &admin,
			}},
			EphemeralDuration: &ephemeral,
		}
		got, err := decodeGroup(src)
		if err != nil {
			t.Fatal(err)
		}
		if got.ID != src.ID || got.AddressingMode != "pn" || got.Subject != "Team <A>" || got.Size != 2 || !got.Restrict || got.Announce {
			t.Fatalf("group %+v", got)
		}
		if got.Owner == nil || *got.Owner != owner || got.Desc == nil || *got.Desc != desc {
			t.Fatalf("pointers %+v", got)
		}
		if got.SubjectTime == nil || *got.SubjectTime != 10 || got.Creation == nil || *got.Creation != 20 {
			t.Fatalf("times %+v", got)
		}
		if got.EphemeralDuration == nil || *got.EphemeralDuration != 86400 {
			t.Fatalf("ephemeral %+v", got)
		}
		if len(got.Participants) != 1 || got.Participants[0].ID != "2@s.whatsapp.net" || got.Participants[0].LID != nil {
			t.Fatalf("members %+v", got.Participants)
		}
		if got.Participants[0].PhoneNumber == nil || *got.Participants[0].PhoneNumber != phone || got.Participants[0].Admin == nil || *got.Participants[0].Admin != admin {
			t.Fatalf("member fields %+v", got.Participants[0])
		}
		raw, err := encodeJSON(src)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), `\u003c`) || strings.Contains(string(raw), `\u0026`) {
			t.Fatalf("escaped %s", raw)
		}

		list, err := decodeGroups([]groupJSON{src, {ID: "b@g.us", Subject: "x < y", Participants: []participantJSON{}}})
		if err != nil {
			t.Fatal(err)
		}
		if len(list) != 2 || list[1].ID != "b@g.us" || list[1].Subject != "x < y" || list[1].Desc != nil || list[1].EphemeralDuration != nil || len(list[1].Participants) != 0 {
			t.Fatalf("list %+v", list)
		}
		var none []groupJSON
		empty, err := decodeGroups(none)
		if err != nil {
			t.Fatal(err)
		}
		if empty != nil {
			t.Fatalf("nil list %#v", empty)
		}
		blank, err := decodeGroups([]groupJSON{})
		if err != nil {
			t.Fatal(err)
		}
		if blank == nil || len(blank) != 0 {
			t.Fatalf("empty list %#v", blank)
		}
	})
}

// groupJSON matches the unexported engine group tags.
type groupJSON struct {
	ID                  string            `json:"id"`
	AddressingMode      string            `json:"addressingMode"`
	Owner               *string           `json:"owner"`
	OwnerPN             *string           `json:"ownerPn"`
	Subject             string            `json:"subject"`
	SubjectOwner        *string           `json:"subjectOwner"`
	SubjectOwnerPN      *string           `json:"subjectOwnerPn"`
	SubjectTime         *int64            `json:"subjectTime"`
	Size                int               `json:"size"`
	Creation            *int64            `json:"creation"`
	Desc                *string           `json:"desc"`
	DescID              *string           `json:"descId"`
	DescOwner           *string           `json:"descOwner"`
	DescOwnerPN         *string           `json:"descOwnerPn"`
	DescTime            *int64            `json:"descTime"`
	LinkedParent        *string           `json:"linkedParent"`
	Restrict            bool              `json:"restrict"`
	Announce            bool              `json:"announce"`
	MemberAddMode       bool              `json:"memberAddMode"`
	JoinApprovalMode    bool              `json:"joinApprovalMode"`
	IsCommunity         bool              `json:"isCommunity"`
	IsCommunityAnnounce bool              `json:"isCommunityAnnounce"`
	Participants        []participantJSON `json:"participants"`
	EphemeralDuration   *uint32           `json:"ephemeralDuration,omitempty"`
}

type participantJSON struct {
	ID          string  `json:"id"`
	PhoneNumber *string `json:"phoneNumber"`
	LID         *string `json:"lid"`
	Admin       *string `json:"admin"`
}
