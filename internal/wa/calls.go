package wa

import (
	"context"
	"log/slog"
	"time"

	"github.com/benalexb/zappaz-go/internal/clock"
	waBinary "go.mau.fi/whatsmeow/binary"
	"go.mau.fi/whatsmeow/types"
)

// callEvent is one Baileys WACallEvent. Date is an ISO-8601 string with milliseconds.
type callEvent struct {
	ID       string  `json:"id"`
	From     string  `json:"from"`
	ChatID   string  `json:"chatId"`
	GroupJID *string `json:"groupJid"`
	IsGroup  bool    `json:"isGroup"`
	IsVideo  bool    `json:"isVideo"`
	Status   string  `json:"status"`
	Date     string  `json:"date"`
	Offline  bool    `json:"offline"`
}

type callInput struct {
	meta   types.BasicCallMeta
	status string
	video  bool
	group  bool
	offer  bool
}

type callOffer struct {
	video bool
	group bool
	at    time.Time
}

func (rt *Runtime) onCall(ctx context.Context, in callInput) {
	from := in.meta.CallCreator
	if from.IsEmpty() {
		from = in.meta.From
	}
	var group *string
	isGroup := in.group || !in.meta.GroupJID.IsEmpty()
	if !in.meta.GroupJID.IsEmpty() {
		value := nonAD(in.meta.GroupJID)
		group = &value
	}
	video := in.video
	if in.offer {
		rt.rememberCall(in.meta.CallID, video, isGroup)
	} else if cached, ok := rt.cachedCall(in.meta.CallID); ok {
		video = cached.video
		if cached.group {
			isGroup = true
		}
	}
	if in.offer {
		rt.rejectOrNote(ctx, nonAD(from), in.meta.CallID)
	}
	rt.forward("call", []callEvent{{
		ID: in.meta.CallID, From: nonAD(from), ChatID: nonAD(in.meta.From), GroupJID: group,
		IsGroup: isGroup, IsVideo: video, Status: in.status, Date: iso(in.meta.Timestamp), Offline: false,
	}})
}

// rejectOrNote rejects the offer when configured. The text reply waits for the send path (§15).
func (rt *Runtime) rejectOrNote(ctx context.Context, from, callID string) {
	rt.mu.Lock()
	reject := rt.cfg.RejectCalls
	reply := rt.cfg.MessageOnCall != ""
	cli := rt.client
	rt.mu.Unlock()
	if reject && cli != nil && from != "" {
		if err := cli.RejectCall(ctx, from, callID); err != nil {
			slog.Warn("reject call", "sessionId", rt.id, "err", err)
		}
	}
	if reply {
		slog.Debug("message on call skipped", "sessionId", rt.id)
	}
}

func (rt *Runtime) rememberCall(id string, video, group bool) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	rt.sweepCallsLocked()
	if rt.calls == nil {
		rt.calls = map[string]callOffer{}
	}
	rt.calls[id] = callOffer{video: video, group: group, at: clock.Now()}
}

func (rt *Runtime) cachedCall(id string) (callOffer, bool) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	rt.sweepCallsLocked()
	item, ok := rt.calls[id]
	return item, ok
}

func (rt *Runtime) sweepCallsLocked() {
	if len(rt.calls) == 0 {
		return
	}
	now := clock.Now()
	for id, item := range rt.calls {
		if now.Sub(item.at) >= 10*time.Minute {
			delete(rt.calls, id)
		}
	}
}

func callVideo(node *waBinary.Node) bool {
	if node == nil {
		return false
	}
	_, ok := node.GetOptionalChildByTag("video")
	return ok
}

func nonAD(jid types.JID) string {
	if jid.IsEmpty() {
		return ""
	}
	return jid.ToNonAD().String()
}
