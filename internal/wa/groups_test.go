package wa

import (
	"encoding/json"
	"sync"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/proto/waSyncAction"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

func TestGroupBlocklistAndLabelForwards(t *testing.T) {
	cli := newFake(true)
	fwd := &eventForward{}
	eng := callEngine(t, cli, fwd)
	if err := eng.Connect(t.Context(), "s"); err != nil {
		t.Fatal(err)
	}
	group := types.NewJID("120363000000001", types.GroupServer)
	owner := types.NewJID("5511888000001", types.DefaultUserServer)
	member := types.NewJID("5511888000002", types.DefaultUserServer)
	if !cli.emit(&events.JoinedGroup{GroupInfo: types.GroupInfo{
		JID: group, OwnerJID: owner, GroupCreated: time.Unix(1700000000, 0),
		AddressingMode: types.AddressingModePN,
		GroupName:      types.GroupName{Name: "Time"},
		GroupLocked:    types.GroupLocked{IsLocked: true},
		Participants:   []types.GroupParticipant{{JID: member, PhoneNumber: member, IsAdmin: true}},
	}}) {
		t.Fatal("join")
	}
	upsert, ok := fwd.take(t, "groups.upsert").([]groupDTO)
	if !ok || len(upsert) != 1 {
		t.Fatalf("%T", fwd.items)
	}
	raw, err := json.Marshal(upsert[0])
	if err != nil {
		t.Fatal(err)
	}
	if upsert[0].ID != group.String() || upsert[0].Subject != "Time" || upsert[0].Size != 1 || !upsert[0].Restrict {
		t.Fatalf("%+v", upsert[0])
	}
	if upsert[0].Owner == nil || *upsert[0].Owner != owner.String() || upsert[0].Creation == nil || *upsert[0].Creation != 1700000000 {
		t.Fatalf("%+v", upsert[0])
	}
	if upsert[0].Desc != nil || upsert[0].EphemeralDuration != nil || len(upsert[0].Participants) != 1 || upsert[0].Participants[0].Admin == nil || *upsert[0].Participants[0].Admin != "admin" {
		t.Fatal(string(raw))
	}
	sender := owner
	if !cli.emit(&events.GroupInfo{
		JID: group, Sender: &sender,
		Name:  &types.GroupName{Name: "Novo", NameSetAt: time.Unix(1700000001, 0), NameSetBy: owner},
		Join:  []types.JID{member},
		Leave: []types.JID{owner},
	}) {
		t.Fatal("info")
	}
	update, ok := fwd.take(t, "groups.update").([]map[string]any)
	if !ok || len(update) != 1 || update[0]["subject"] != "Novo" || update[0]["author"] != owner.String() {
		t.Fatal(update)
	}
	if _, present := update[0]["desc"]; present {
		t.Fatal(update[0])
	}
	added := fwd.take(t, "group-participants.update").(map[string]any)
	removed := fwd.take(t, "group-participants.update").(map[string]any)
	if added["action"] != "add" || removed["action"] != "remove" {
		t.Fatal(added, removed)
	}
	if !cli.emit(&events.Blocklist{Changes: []events.BlocklistChange{{JID: member, Action: events.BlocklistChangeActionBlock}}}) {
		t.Fatal("set")
	}
	set := fwd.take(t, "blocklist.set").(map[string]any)
	if list, _ := set["blocklist"].([]string); len(list) != 1 || list[0] != member.String() {
		t.Fatal(set)
	}
	if !cli.emit(&events.Blocklist{
		Action: events.BlocklistActionModify,
		Changes: []events.BlocklistChange{
			{JID: member, Action: events.BlocklistChangeActionUnblock},
			{JID: owner, Action: events.BlocklistChangeActionBlock},
		},
	}) {
		t.Fatal("update")
	}
	block := fwd.take(t, "blocklist.update").(map[string]any)
	unblock := fwd.take(t, "blocklist.update").(map[string]any)
	if block["type"] != "add" || unblock["type"] != "remove" {
		t.Fatal(block, unblock)
	}
	color := int32(3)
	if !cli.emit(&events.LabelEdit{LabelID: "7", Action: &waSyncAction.LabelEditAction{
		Name: proto.String("Sales"), Color: proto.Int32(color), Deleted: proto.Bool(false), PredefinedID: proto.Int32(9),
	}}) {
		t.Fatal("label")
	}
	label := fwd.take(t, "labels.edit").(labelEditEvent)
	if label.ID != "7" || label.Name != "Sales" || label.Color != 3 || label.Deleted || label.PredefinedID == nil || *label.PredefinedID != 9 {
		t.Fatalf("%+v", label)
	}
	if !cli.emit(&events.LabelAssociationChat{
		JID: member, LabelID: "7", Action: &waSyncAction.LabelAssociationAction{Labeled: proto.Bool(true)},
	}) {
		t.Fatal("association")
	}
	link := fwd.take(t, "labels.association").(labelAssociationEvent)
	if link.Type != "add" || link.Association.Type != "chat" || link.Association.ChatID != member.String() || link.Association.LabelID != "7" {
		t.Fatalf("%+v", link)
	}
}

type eventForward struct {
	mu    sync.Mutex
	items []forwarded
}

type forwarded struct {
	event string
	body  any
}

func (f *eventForward) Forward(_ string, event string, payload any) {
	f.mu.Lock()
	f.items = append(f.items, forwarded{event: event, body: payload})
	f.mu.Unlock()
}

func (f *eventForward) take(t *testing.T, event string) any {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, item := range f.items {
		if item.event != event {
			continue
		}
		f.items = append(f.items[:i], f.items[i+1:]...)
		return item.body
	}
	t.Fatalf("missing %s", event)
	return nil
}
