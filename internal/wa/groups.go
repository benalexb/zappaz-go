package wa

import (
	"context"
	"fmt"
	"time"

	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

type groupDTO struct {
	ID                  string             `json:"id"`
	AddressingMode      string             `json:"addressingMode"`
	Owner               *string            `json:"owner"`
	OwnerPN             *string            `json:"ownerPn"`
	Subject             string             `json:"subject"`
	SubjectOwner        *string            `json:"subjectOwner"`
	SubjectOwnerPN      *string            `json:"subjectOwnerPn"`
	SubjectTime         *int64             `json:"subjectTime"`
	Size                int                `json:"size"`
	Creation            *int64             `json:"creation"`
	Desc                *string            `json:"desc"`
	DescID              *string            `json:"descId"`
	DescOwner           *string            `json:"descOwner"`
	DescOwnerPN         *string            `json:"descOwnerPn"`
	DescTime            *int64             `json:"descTime"`
	LinkedParent        *string            `json:"linkedParent"`
	Restrict            bool               `json:"restrict"`
	Announce            bool               `json:"announce"`
	MemberAddMode       bool               `json:"memberAddMode"`
	JoinApprovalMode    bool               `json:"joinApprovalMode"`
	IsCommunity         bool               `json:"isCommunity"`
	IsCommunityAnnounce bool               `json:"isCommunityAnnounce"`
	Participants        []groupParticipant `json:"participants"`
	EphemeralDuration   *uint32            `json:"ephemeralDuration,omitempty"`
}

type groupParticipant struct {
	ID          string  `json:"id"`
	PhoneNumber *string `json:"phoneNumber"`
	LID         *string `json:"lid"`
	Admin       *string `json:"admin"`
}

type labelEditEvent struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Color        int32  `json:"color"`
	Deleted      bool   `json:"deleted"`
	PredefinedID *int32 `json:"predefinedId"`
}

type labelAssociationEvent struct {
	Association labelAssociation `json:"association"`
	Type        string           `json:"type"`
}

type labelAssociation struct {
	Type    string `json:"type"`
	ChatID  string `json:"chatId"`
	LabelID string `json:"labelId"`
}

func (rt *Runtime) onJoinedGroup(ctx context.Context, evt *events.JoinedGroup) bool {
	if !rt.storeGroupName(ctx, evt.JID, evt.Name) {
		return false
	}
	rt.forward("groups.upsert", []groupDTO{groupFromInfo(evt.GroupInfo)})
	return true
}

func (rt *Runtime) onGroupInfo(ctx context.Context, evt *events.GroupInfo) bool {
	if evt.Name != nil && !rt.storeGroupName(ctx, evt.JID, evt.Name.Name) {
		return false
	}
	if len(evt.Promote)+len(evt.Demote) > 0 {
		rt.mu.Lock()
		delete(rt.admins, evt.JID.ToNonAD())
		rt.mu.Unlock()
	}
	rt.forward("groups.update", []map[string]any{groupUpdate(evt)})
	for _, item := range []struct {
		action string
		jids   []types.JID
	}{
		{"add", evt.Join},
		{"remove", evt.Leave},
		{"promote", evt.Promote},
		{"demote", evt.Demote},
	} {
		if len(item.jids) == 0 {
			continue
		}
		rt.forward("group-participants.update", participantUpdate(evt, item.action, item.jids))
	}
	return true
}

// storeGroupName reports false when WhatsApp has to deliver the event again.
func (rt *Runtime) storeGroupName(ctx context.Context, jid types.JID, name string) bool {
	sink := rt.sink()
	if sink == nil {
		return true
	}
	err := sink.StoreGroupNames(ctx, rt.id, []GroupName{{JID: nonAD(jid), Name: name}})
	return rt.ack(err)
}

// loadGroupNames asks for the groups once for each login. WhatsApp sends every later change, also the ones it made
// while the session was away, and it limits how often a client may ask.
func (rt *Runtime) loadGroupNames(ctx context.Context, cli Client) error {
	api, ok := cli.(groupAPI)
	sink := rt.sink()
	if !ok || sink == nil {
		return nil
	}
	login := cli.DeviceJID()
	rt.mu.Lock()
	loaded := login != "" && rt.groupsLogin == login
	rt.mu.Unlock()
	if loaded {
		return nil
	}
	infos, err := api.GetJoinedGroups(ctx)
	if err != nil {
		return fmt.Errorf("list groups: %w", err)
	}
	names := make([]GroupName, 0, len(infos))
	for _, info := range infos {
		if info != nil {
			names = append(names, GroupName{JID: nonAD(info.JID), Name: info.Name})
		}
	}
	if err := sink.StoreGroupNames(ctx, rt.id, names); err != nil {
		return err
	}
	rt.mu.Lock()
	rt.groupsLogin = login
	rt.mu.Unlock()
	return nil
}

func (rt *Runtime) onBlocklist(evt *events.Blocklist) {
	if evt.Action == events.BlocklistActionDefault {
		rt.forward("blocklist.set", map[string]any{"blocklist": changeJIDs(evt.Changes, "")})
		return
	}
	added := changeJIDs(evt.Changes, events.BlocklistChangeActionBlock)
	removed := changeJIDs(evt.Changes, events.BlocklistChangeActionUnblock)
	if len(added) > 0 {
		rt.forward("blocklist.update", map[string]any{"blocklist": added, "type": "add"})
	}
	if len(removed) > 0 {
		rt.forward("blocklist.update", map[string]any{"blocklist": removed, "type": "remove"})
	}
}

func (rt *Runtime) onLabelEdit(evt *events.LabelEdit) {
	body := labelEditEvent{ID: evt.LabelID}
	if evt.Action != nil {
		body.Name = evt.Action.GetName()
		body.Color = evt.Action.GetColor()
		body.Deleted = evt.Action.GetDeleted()
		if evt.Action.PredefinedID != nil {
			body.PredefinedID = evt.Action.PredefinedID
		}
	}
	rt.forward("labels.edit", body)
}

func (rt *Runtime) onLabelAssociation(evt *events.LabelAssociationChat) {
	kind := "remove"
	if evt.Action != nil && evt.Action.GetLabeled() {
		kind = "add"
	}
	rt.forward("labels.association", labelAssociationEvent{
		Association: labelAssociation{Type: "chat", ChatID: nonAD(evt.JID), LabelID: evt.LabelID},
		Type:        kind,
	})
}

func groupFromInfo(info types.GroupInfo) groupDTO {
	size := info.ParticipantCount
	if size == 0 {
		size = len(info.Participants)
	}
	body := groupDTO{
		ID: nonAD(info.JID), AddressingMode: string(info.AddressingMode),
		Owner: optionalJID(info.OwnerJID), OwnerPN: optionalJID(info.OwnerPN),
		Subject: info.Name, SubjectOwner: optionalJID(info.NameSetBy), SubjectOwnerPN: optionalJID(info.NameSetByPN),
		SubjectTime: unixSeconds(info.NameSetAt), Size: size, Creation: unixSeconds(info.GroupCreated),
		Desc: textOrNil(info.Topic), DescID: textOrNil(info.TopicID),
		DescOwner: optionalJID(info.TopicSetBy), DescOwnerPN: optionalJID(info.TopicSetByPN), DescTime: unixSeconds(info.TopicSetAt),
		LinkedParent: optionalJID(info.LinkedParentJID), Restrict: info.IsLocked, Announce: info.IsAnnounce,
		MemberAddMode:    info.MemberAddMode == types.GroupMemberAddModeAllMember,
		JoinApprovalMode: info.IsJoinApprovalRequired, IsCommunity: info.IsParent, IsCommunityAnnounce: info.IsDefaultSubGroup,
		Participants: make([]groupParticipant, 0, len(info.Participants)),
	}
	if info.TopicDeleted {
		body.Desc = nil
	}
	if info.IsEphemeral {
		body.EphemeralDuration = &info.DisappearingTimer
	}
	for _, item := range info.Participants {
		body.Participants = append(body.Participants, groupParticipant{
			ID: nonAD(item.JID), PhoneNumber: optionalJID(item.PhoneNumber), LID: optionalJID(item.LID), Admin: adminRank(item),
		})
	}
	return body
}

func groupUpdate(evt *events.GroupInfo) map[string]any {
	out := map[string]any{"id": nonAD(evt.JID), "author": senderJID(evt.Sender)}
	if evt.Name != nil {
		out["subject"] = evt.Name.Name
		out["subjectOwner"] = optionalJID(evt.Name.NameSetBy)
		out["subjectOwnerPn"] = optionalJID(evt.Name.NameSetByPN)
		out["subjectTime"] = unixSeconds(evt.Name.NameSetAt)
	}
	if evt.Topic != nil {
		desc := textOrNil(evt.Topic.Topic)
		if evt.Topic.TopicDeleted {
			desc = nil
		}
		out["desc"] = desc
		out["descId"] = textOrNil(evt.Topic.TopicID)
		out["descOwner"] = optionalJID(evt.Topic.TopicSetBy)
		out["descOwnerPn"] = optionalJID(evt.Topic.TopicSetByPN)
		out["descTime"] = unixSeconds(evt.Topic.TopicSetAt)
	}
	if evt.Locked != nil {
		out["restrict"] = evt.Locked.IsLocked
	}
	if evt.Announce != nil {
		out["announce"] = evt.Announce.IsAnnounce
	}
	if evt.Ephemeral != nil {
		if evt.Ephemeral.IsEphemeral {
			out["ephemeralDuration"] = evt.Ephemeral.DisappearingTimer
		} else {
			out["ephemeralDuration"] = nil
		}
	}
	if evt.MembershipApprovalMode != nil {
		out["joinApprovalMode"] = evt.MembershipApprovalMode.IsJoinApprovalRequired
	}
	return out
}

func participantUpdate(evt *events.GroupInfo, action string, jids []types.JID) map[string]any {
	return map[string]any{
		"id": nonAD(evt.JID), "author": senderJID(evt.Sender),
		"participants": jidValues(jids), "action": action,
	}
}

func changeJIDs(changes []events.BlocklistChange, want events.BlocklistChangeAction) []string {
	out := make([]string, 0, len(changes))
	for _, change := range changes {
		if want != "" && change.Action != want {
			continue
		}
		out = append(out, nonAD(change.JID))
	}
	return out
}

func jidValues(jids []types.JID) []string {
	out := make([]string, 0, len(jids))
	for _, jid := range jids {
		out = append(out, nonAD(jid))
	}
	return out
}

func adminRank(item types.GroupParticipant) *string {
	if item.IsSuperAdmin {
		return textOrNil("superadmin")
	}
	if item.IsAdmin {
		return textOrNil("admin")
	}
	return nil
}

func senderJID(jid *types.JID) any {
	if jid == nil || jid.IsEmpty() {
		return nil
	}
	return nonAD(*jid)
}

func optionalJID(jid types.JID) *string {
	return textOrNil(nonAD(jid))
}

func textOrNil(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

func unixSeconds(t time.Time) *int64 {
	if t.IsZero() {
		return nil
	}
	value := t.Unix()
	return &value
}
