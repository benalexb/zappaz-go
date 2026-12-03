package wa

import (
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"google.golang.org/protobuf/encoding/protojson"
)

// SendResponseJSON is the Baileys WebMessageInfo object returned for a send.
// key, messageTimestamp, participant and status are handwritten: protobufjs
// toJSON stringifies int64, and a send is PENDING until a receipt arrives.
// protojson keeps whatsmeow acronyms, so every message object key is renamed
// with BaileysJSONName. Message bodies, JIDs and URLs are not logged.
func SendResponseJSON(env *normalize.Envelope) (map[string]any, error) {
	message, err := responseMessage(env)
	if err != nil {
		return nil, err
	}
	out := map[string]any{
		"key":              responseKey(env.Key()),
		"message":          message,
		"messageTimestamp": responseTimestamp(env),
		"status":           "PENDING",
	}
	if participant := responseParticipant(env); participant != "" {
		out["participant"] = participant
	}
	return out, nil
}

func responseKey(key normalize.Key) map[string]any {
	out := map[string]any{
		"remoteJid": key.RemoteJID,
		"fromMe":    key.FromMe,
		"id":        key.ID,
	}
	if key.Participant != "" {
		out["participant"] = key.Participant
	}
	return out
}

func responseTimestamp(env *normalize.Envelope) string {
	if env == nil || env.Info == nil {
		return "0"
	}
	return strconv.FormatUint(env.Info.GetMessageTimestamp(), 10)
}

func responseParticipant(env *normalize.Envelope) string {
	if env == nil || env.Info == nil {
		return ""
	}
	return env.Info.GetParticipant()
}

func responseMessage(env *normalize.Envelope) (map[string]any, error) {
	if env == nil || env.Info == nil || env.Info.GetMessage() == nil {
		return map[string]any{}, nil
	}
	raw, err := (protojson.MarshalOptions{UseProtoNames: false, EmitUnpopulated: false}).Marshal(env.Info.GetMessage())
	if err != nil {
		return nil, fmt.Errorf("marshal response message: %w", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return nil, fmt.Errorf("decode response message: %w", err)
	}
	if decoded == nil {
		return map[string]any{}, nil
	}
	return renameBaileysMap(decoded), nil
}

func renameBaileysMap(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for key, value := range in {
		out[BaileysJSONName(key)] = renameBaileysValue(value)
	}
	return out
}

func renameBaileysValue(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		return renameBaileysMap(typed)
	case []any:
		for i, item := range typed {
			typed[i] = renameBaileysValue(item)
		}
		return typed
	default:
		return value
	}
}
