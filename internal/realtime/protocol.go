package realtime

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"regexp"

	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/jsutil"
	"github.com/coder/websocket"
	"github.com/google/uuid"
)

const (
	closeUnauthorized websocket.StatusCode = 4401
	closeLimited      websocket.StatusCode = 4429
	closeHeartbeat    websocket.StatusCode = 4408
	closeRevoked      websocket.StatusCode = 4000
	maxFrame                               = 16384
	maxSubscriptions                       = 100
	maxIDLen                               = 1024
)

var (
	credentialKey = regexp.MustCompile(`(?i)token|authorization|api.?key`)
	uuidPattern   = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
)

type inbound struct {
	T     string          `json:"t"`
	Event string          `json:"event"`
	Data  json.RawMessage `json:"data"`
	Ack   *int64          `json:"ack"`
}

func encode(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSpace(buf.Bytes()), nil
}

func eventID() string { return uuid.NewString() }

func isoNow() string { return clock.Now().Format("2006-01-02T15:04:05.000Z") }

func jsonObject(raw json.RawMessage) (map[string]json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var obj map[string]json.RawMessage
	if err := dec.Decode(&obj); err != nil || obj == nil {
		if err == nil {
			err = errors.New("empty object")
		}
		return nil, err
	}
	var extra json.RawMessage
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, errTrailing
		}
		return nil, err
	}
	return obj, nil
}

var errTrailing = errors.New("trailing json")

func jsonString(raw json.RawMessage) (string, bool) {
	if len(raw) == 0 {
		return "", false
	}
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return "", false
	}
	return value, true
}

func boundedID(value string) bool {
	n := jsutil.LenUTF16(value)
	return n >= 1 && n <= maxIDLen
}

func isUUID(value string) bool { return uuidPattern.MatchString(value) }
