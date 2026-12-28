package wa

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/benalexb/zappaz-go/internal/logging"
	"github.com/benalexb/zappaz-go/internal/outbound"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waCompanionReg"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/proto/waWa6"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

// Open builds the process engine on the shared SQL connection.
func Open(sqlDB *sql.DB, db Store, sink MessageSink) *Engine {
	container := newDeviceContainer(sqlDB)
	return NewWith(Deps{
		Store:   db,
		Devices: &sqlDevices{container: container.Container},
		Opener:  &meowOpener{container: container, socketTimeout: socketTimeout},
		Sink:    sink,
	})
}

// socketTimeout limits the time until the websocket is open. whatsmeow has no limit there. It is the time that
// whatsmeow gives the next step, the noise handshake.
const socketTimeout = 20 * time.Second

type meowOpener struct {
	container     *deviceContainer
	socketTimeout time.Duration
}

func (o *meowOpener) Open(ctx context.Context, sessionID, deviceJID string, payload func() (string, bool), reconnect func(error) bool) (Client, string, error) {
	var device *store.Device
	used := ""
	if deviceJID != "" {
		jid, err := types.ParseJID(deviceJID)
		if err != nil {
			return nil, "", fmt.Errorf("parse device jid: %w", err)
		}
		loaded, err := o.container.GetDevice(ctx, jid)
		if err != nil {
			return nil, "", fmt.Errorf("load whatsmeow device: %w", err)
		}
		device = loaded
		if device != nil && device.ID != nil {
			used = device.ID.String()
		}
	}
	if device == nil {
		device = o.container.NewDevice()
		used = ""
	}
	o.container.attach(device)
	cli := whatsmeow.NewClient(device, logging.WhatsmeowLogger(sessionID))
	cli.SetMediaHTTPClient(outbound.MediaHTTPClient())
	socket := outbound.WhatsAppSocketHTTPClient(o.socketTimeout)
	cli.SetWebsocketHTTPClient(socket)
	cli.SetPreLoginHTTPClient(socket)
	// Without it, a client that was closed during a background reconnect can connect again. Every acknowledgement uses
	// this context too, so nothing is acknowledged after the handlers can no longer store.
	cli.BackgroundEventCtx = ctx
	cli.EnableAutoReconnect = true
	cli.InitialAutoReconnect = true
	cli.SynchronousAck = true
	cli.EnableDecryptedEventBuffer = true
	cli.UseRetryMessageStore = true
	cli.AutomaticMessageRerequestFromPhone = true
	// whatsmeow keeps the batches that it has to download in memory and drops them when this client is replaced.
	cli.ManualHistorySyncDownload = true
	cli.AddEventHandler(func(evt any) {
		if change, ok := evt.(*events.IdentityChange); ok {
			dropOldSessions(ctx, sessionID, device, change)
		}
	})
	cli.AutoReconnectHook = func(err error) bool {
		if cli.AutoReconnectErrors > 30 {
			cli.AutoReconnectErrors = 30
		}
		if reconnect == nil {
			return true
		}
		return reconnect(err)
	}
	cli.GetClientPayload = func() *waWa6.ClientPayload {
		body := cli.Store.GetClientPayload()
		reg := body.GetDevicePairingData()
		if reg == nil || payload == nil {
			return body
		}
		var props waCompanionReg.DeviceProps
		if err := proto.Unmarshal(reg.GetDeviceProps(), &props); err != nil {
			return body
		}
		name, full := payload()
		props.Os = proto.String(name)
		props.PlatformType = waCompanionReg.DeviceProps_CHROME.Enum()
		props.RequireFullSync = proto.Bool(full)
		if raw, err := proto.Marshal(&props); err == nil {
			reg.DeviceProps = raw
		}
		return body
	}
	return &meowClient{cli: cli}, used, nil
}

type meowClient struct{ cli *whatsmeow.Client }

// Optional capabilities are detected with a type assertion on Client.
// *meowClient must implement each one or the build fails. A test fake can omit them.
var (
	_ Client               = (*meowClient)(nil)
	_ pollDecryptor        = (*meowClient)(nil)
	_ lidPhone             = (*meowClient)(nil)
	_ messageSender        = (*meowClient)(nil)
	_ editBuilder          = (*meowClient)(nil)
	_ pnToLID              = (*meowClient)(nil)
	_ MediaUploader        = (*meowClient)(nil)
	_ mediaDownloader      = (*meowClient)(nil)
	_ historyDownloader    = (*meowClient)(nil)
	_ historyRequester     = (*meowClient)(nil)
	_ sessionActions       = (*meowClient)(nil)
	_ groupAPI             = (*meowClient)(nil)
	_ profilePictureLookup = (*meowClient)(nil)
	_ numberLookup         = (*meowClient)(nil)
	_ interface {
		ProfilePicture(context.Context, string) (*string, error)
	} = (*meowClient)(nil)
)

func (m *meowClient) Connect() error                   { return m.cli.Connect() }
func (m *meowClient) Disconnect()                      { m.cli.Disconnect() }
func (m *meowClient) Logout(ctx context.Context) error { return m.cli.Logout(ctx) }

func (m *meowClient) Paired() bool {
	return m.cli.Store != nil && m.cli.Store.ID != nil
}

func (m *meowClient) DeviceJID() string {
	if m.cli.Store == nil || m.cli.Store.ID == nil {
		return ""
	}
	return m.cli.Store.ID.String()
}

func (m *meowClient) UserJID() string {
	if m.cli.Store == nil || m.cli.Store.ID == nil {
		return ""
	}
	return m.cli.Store.ID.ToNonAD().String()
}

func (m *meowClient) LID() string {
	if m.cli.Store == nil || m.cli.Store.LID.User == "" {
		return ""
	}
	return m.cli.Store.LID.ToNonAD().String()
}

func (m *meowClient) QR(ctx context.Context) (<-chan QRItem, error) {
	ch, err := m.cli.GetQRChannel(ctx)
	if errors.Is(err, whatsmeow.ErrQRStoreContainsID) {
		return nil, ErrAlreadyPaired
	}
	if errors.Is(err, whatsmeow.ErrQRAlreadyConnected) {
		return nil, ErrQRConnected
	}
	if err != nil {
		return nil, err
	}
	out := make(chan QRItem)
	go func() {
		defer close(out)
		for {
			select {
			case <-ctx.Done():
				return
			case item, ok := <-ch:
				if !ok {
					return
				}
				next := QRItem{Event: item.Event, Code: item.Code, Err: item.Error, Passkey: item.PasskeyRequest != nil || item.Event == whatsmeow.QRChannelEventPasskeyRequest}
				select {
				case out <- next:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return out, nil
}

func (m *meowClient) Delete(ctx context.Context) error {
	// A device that never paired has no row, and Store.Delete fails without an ID.
	if m.cli.Store == nil || m.cli.Store.ID == nil {
		return nil
	}
	err := m.cli.Store.Delete(ctx)
	if err == nil || errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	return err
}

func (m *meowClient) OnEvent(fn func(any) bool) {
	m.cli.AddEventHandlerWithSuccessStatus(fn)
}

// PNForLID resolves a LID to a phone JID from the device's LID map. Empty means unknown.
func (m *meowClient) PNForLID(ctx context.Context, lid string) (string, error) {
	if m.cli == nil || m.cli.Store == nil || m.cli.Store.LIDs == nil {
		return "", nil
	}
	parsed, err := types.ParseJID(lid)
	if err != nil {
		return "", err
	}
	pn, err := m.cli.Store.LIDs.GetPNForLID(ctx, parsed)
	if err != nil || pn.IsEmpty() {
		return "", err
	}
	return pn.ToNonAD().String(), nil
}

func (m *meowClient) SendPresence(ctx context.Context, available bool) error {
	state := types.PresenceUnavailable
	if available {
		state = types.PresenceAvailable
	}
	return m.cli.SendPresence(ctx, state)
}

func (m *meowClient) SubscribePresence(ctx context.Context, raw string) error {
	jid, err := types.ParseJID(raw)
	if err != nil {
		return err
	}
	return m.cli.SubscribePresence(ctx, jid)
}

func (m *meowClient) SetAutoReconnect(on bool) { m.cli.EnableAutoReconnect = on }

func (m *meowClient) RejectCall(ctx context.Context, from, callID string) error {
	jid, err := types.ParseJID(from)
	if err != nil {
		return err
	}
	return m.cli.RejectCall(ctx, jid, callID)
}

func (m *meowClient) Upload(ctx context.Context, plaintext []byte, appInfo whatsmeow.MediaType) (whatsmeow.UploadResponse, error) {
	return m.cli.Upload(ctx, plaintext, appInfo)
}

func (m *meowClient) DownloadToFile(ctx context.Context, msg whatsmeow.DownloadableMessage, file whatsmeow.File) error {
	return m.cli.DownloadToFile(ctx, msg, file)
}

// DownloadHistorySync also makes whatsmeow store what it needs from the batch, such as LID mappings and message secrets.
// That is done when it returns. In the background, it could store after a logout deleted the device. When a write failed
// for a reason that can pass, it returns the batch and an error, so that the batch is tried again.
func (m *meowClient) DownloadHistorySync(ctx context.Context, notif *waE2E.HistorySyncNotification) (*waHistorySync.HistorySync, error) {
	lost := &lostWrite{}
	data, err := m.cli.DownloadHistorySync(context.WithValue(ctx, lostWriteKey{}, lost), notif, true)
	if err != nil {
		return nil, err
	}
	lost.mu.Lock()
	defer lost.mu.Unlock()
	if lost.err != nil {
		return data, fmt.Errorf("store for whatsmeow: %w", lost.err)
	}
	return data, nil
}

func (m *meowClient) DeleteHistorySync(ctx context.Context, notif *waE2E.HistorySyncNotification) error {
	return m.cli.DeleteMedia(ctx, whatsmeow.MediaHistory, notif.GetDirectPath(), notif.GetFileEncSHA256(), notif.GetEncHandle())
}

func (m *meowClient) NewRequestID() string { return m.cli.GenerateMessageID() }

// RequestHistory does what SendPeerMessage does, with an ID that is known before the phone can answer.
func (m *meowClient) RequestHistory(ctx context.Context, id string, before *types.MessageInfo, count int) error {
	own := m.cli.Store.GetJID().ToNonAD()
	if own.IsEmpty() {
		return whatsmeow.ErrNotLoggedIn
	}
	_, err := m.cli.SendMessage(ctx, own, m.cli.BuildHistorySyncRequest(before, count), whatsmeow.SendRequestExtra{ID: id, Peer: true})
	return err
}

func (m *meowClient) SendMediaRetryReceipt(ctx context.Context, message *types.MessageInfo, mediaKey []byte) error {
	return m.cli.SendMediaRetryReceipt(ctx, message, mediaKey)
}

func (m *meowClient) SendMessage(ctx context.Context, to types.JID, message *waE2E.Message) (whatsmeow.SendResponse, error) {
	return m.cli.SendMessage(ctx, to, message)
}

// DecryptPollVote decrypts a live pollUpdateMessage with the poll's stored message secret (§12.9 step 3).
func (m *meowClient) DecryptPollVote(ctx context.Context, evt *events.Message) (*waE2E.PollVoteMessage, error) {
	return m.cli.DecryptPollVote(ctx, evt)
}

func (m *meowClient) SendChatPresence(ctx context.Context, to types.JID, state types.ChatPresence, media types.ChatPresenceMedia) error {
	return m.cli.SendChatPresence(ctx, to, state, media)
}

func (m *meowClient) BuildEdit(chat types.JID, id types.MessageID, newContent *waE2E.Message) *waE2E.Message {
	return m.cli.BuildEdit(chat, id, newContent)
}

// LIDForPN resolves a phone JID to a LID from the device's LID map. Empty means unknown.
func (m *meowClient) LIDForPN(ctx context.Context, pn string) (string, error) {
	if m.cli == nil || m.cli.Store == nil || m.cli.Store.LIDs == nil {
		return "", nil
	}
	parsed, err := types.ParseJID(pn)
	if err != nil {
		return "", err
	}
	lid, err := m.cli.Store.LIDs.GetLIDForPN(ctx, parsed)
	if err != nil || lid.IsEmpty() {
		return "", err
	}
	return lid.ToNonAD().String(), nil
}

type sqlDevices struct{ container *sqlstore.Container }

func (s *sqlDevices) IDs(ctx context.Context) ([]string, error) {
	all, err := s.container.GetAllDevices(ctx)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(all))
	for _, device := range all {
		if device.ID == nil {
			continue
		}
		ids = append(ids, device.ID.String())
	}
	return ids, nil
}

func (s *sqlDevices) Delete(ctx context.Context, id string) error {
	all, err := s.container.GetAllDevices(ctx)
	if err != nil {
		return err
	}
	for _, device := range all {
		if device.ID == nil || device.ID.String() != id {
			continue
		}
		return device.Delete(ctx)
	}
	return nil
}
