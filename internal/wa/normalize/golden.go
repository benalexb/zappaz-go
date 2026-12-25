package normalize

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"

	"go.mau.fi/whatsmeow/proto/waWeb"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// Fixture is one §13.13 golden input. The info object uses Baileys JSON names.
// whatsmeow's proto JSON names differ in case (remoteJID, ID), so decoding walks
// the descriptor and matches fields without regard to case.
type Fixture struct {
	SessionID  string
	OwnJID     string
	Env        *Envelope
	WebhookSet bool
	Webhook    *WebhookFixture
}

// WebhookFixture is the stored row passed to webhookMessage. Nil means no row.
type WebhookFixture struct {
	ID             string
	ConversationID string
	MessageID      string
}

// ParseFixture decodes a *.input.json file.
func ParseFixture(raw []byte) (Fixture, error) {
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return Fixture{}, fmt.Errorf("decode golden input: %w", err)
	}
	info, err := unmarshalInfo(doc["info"])
	if err != nil {
		return Fixture{}, err
	}
	out := Fixture{
		SessionID: fixtureString(doc["sessionId"], "s"),
		OwnJID:    fixtureString(doc["ownJid"], ""),
		Env: &Envelope{
			Info:           info,
			RemoteJIDAlt:   fixtureString(doc["remoteJidAlt"], ""),
			ParticipantAlt: fixtureString(doc["participantAlt"], ""),
			AddressingMode: fixtureString(doc["addressingMode"], ""),
		},
	}
	webhook, ok := doc["webhook"]
	if ok {
		out.WebhookSet = true
		if webhook != nil {
			fields, ok := webhook.(map[string]any)
			if !ok {
				return Fixture{}, fmt.Errorf("webhook: expected an object")
			}
			out.Webhook = &WebhookFixture{
				ID:             fixtureString(fields["id"], ""),
				ConversationID: fixtureString(fields["conversationId"], ""),
				MessageID:      fixtureString(fields["messageId"], ""),
			}
		}
	}
	return out, nil
}

// ApplyGoldenChanges turns a TypeScript output into the one Go must give. raw is
// testdata/changes.json: for each fixture, the values that differ on purpose
// (§29), by JSON pointer. A side without "ts" or "go" does not have the field.
func ApplyGoldenChanges(raw []byte, name string, message map[string]any) error {
	var changes map[string]map[string]map[string]any
	if err := json.Unmarshal(raw, &changes); err != nil {
		return fmt.Errorf("decode golden changes: %w", err)
	}
	for pointer, change := range changes[name] {
		path := strings.Split(strings.TrimPrefix(pointer, "/"), "/")
		parent := any(message)
		for _, key := range path[:len(path)-1] {
			if list, ok := parent.([]any); ok {
				index, err := strconv.Atoi(key)
				if err != nil || index < 0 || index >= len(list) {
					return fmt.Errorf("%s%s: no such item", name, pointer)
				}
				parent = list[index]
				continue
			}
			object, _ := parent.(map[string]any)
			parent = object[key]
		}
		object, ok := parent.(map[string]any)
		if !ok {
			return fmt.Errorf("%s%s: no such object", name, pointer)
		}
		field := path[len(path)-1]
		was, had := object[field]
		if ts, listed := change["ts"]; had != listed || !reflect.DeepEqual(was, ts) {
			return fmt.Errorf("%s%s: the TypeScript output has %v, not %v", name, pointer, was, ts)
		}
		if now, ok := change["go"]; ok {
			object[field] = now
		} else {
			delete(object, field)
		}
	}
	return nil
}

func unmarshalInfo(v any) (*waWeb.WebMessageInfo, error) {
	info := &waWeb.WebMessageInfo{}
	if v == nil {
		return info, nil
	}
	if err := fillMessage(info.ProtoReflect(), v, "info"); err != nil {
		return nil, err
	}
	return info, nil
}

func fillMessage(msg protoreflect.Message, v any, path string) error {
	fields, ok := v.(map[string]any)
	if !ok {
		return fmt.Errorf("%s: expected an object", path)
	}
	index, err := fieldIndex(msg.Descriptor())
	if err != nil {
		return err
	}
	for key, value := range fields {
		if value == nil {
			continue
		}
		fd, ok := index[key]
		if !ok {
			fd, ok = index[strings.ToLower(key)]
		}
		if !ok {
			return fmt.Errorf("%s.%s: unknown field", path, key)
		}
		if err := setField(msg, fd, value, path+"."+key); err != nil {
			return err
		}
	}
	return nil
}

func fieldIndex(md protoreflect.MessageDescriptor) (map[string]protoreflect.FieldDescriptor, error) {
	out := map[string]protoreflect.FieldDescriptor{}
	fds := md.Fields()
	for i := 0; i < fds.Len(); i++ {
		fd := fds.Get(i)
		for _, key := range []string{string(fd.Name()), fd.JSONName(), strings.ToLower(string(fd.Name())), strings.ToLower(fd.JSONName())} {
			if prev, ok := out[key]; ok && prev != fd {
				return nil, fmt.Errorf("ambiguous proto field %s", key)
			}
			out[key] = fd
		}
	}
	return out, nil
}

func setField(msg protoreflect.Message, fd protoreflect.FieldDescriptor, v any, path string) error {
	if fd.IsList() {
		items, ok := v.([]any)
		if !ok {
			return fmt.Errorf("%s: expected an array", path)
		}
		list := msg.Mutable(fd).List()
		for i, item := range items {
			if fd.Kind() == protoreflect.MessageKind {
				if err := fillMessage(list.AppendMutable().Message(), item, fmt.Sprintf("%s[%d]", path, i)); err != nil {
					return err
				}
				continue
			}
			value, err := scalar(fd, item, fmt.Sprintf("%s[%d]", path, i))
			if err != nil {
				return err
			}
			list.Append(value)
		}
		return nil
	}
	if fd.Kind() == protoreflect.MessageKind {
		return fillMessage(msg.Mutable(fd).Message(), v, path)
	}
	value, err := scalar(fd, v, path)
	if err != nil {
		return err
	}
	msg.Set(fd, value)
	return nil
}

func scalar(fd protoreflect.FieldDescriptor, v any, path string) (protoreflect.Value, error) {
	switch fd.Kind() {
	case protoreflect.BoolKind:
		b, ok := v.(bool)
		if !ok {
			return protoreflect.Value{}, fmt.Errorf("%s: expected a bool", path)
		}
		return protoreflect.ValueOfBool(b), nil
	case protoreflect.StringKind:
		s, ok := v.(string)
		if !ok {
			return protoreflect.Value{}, fmt.Errorf("%s: expected a string", path)
		}
		return protoreflect.ValueOfString(s), nil
	case protoreflect.BytesKind:
		b, err := asBytes(v)
		if err != nil {
			return protoreflect.Value{}, fmt.Errorf("%s: %w", path, err)
		}
		return protoreflect.ValueOfBytes(b), nil
	case protoreflect.EnumKind:
		n, err := asEnum(fd, v)
		if err != nil {
			return protoreflect.Value{}, fmt.Errorf("%s: %w", path, err)
		}
		return protoreflect.ValueOfEnum(n), nil
	case protoreflect.Int32Kind, protoreflect.Sint32Kind, protoreflect.Sfixed32Kind:
		n, err := asInt(v)
		if err != nil || n < math.MinInt32 || n > math.MaxInt32 {
			return protoreflect.Value{}, fmt.Errorf("%s: expected an int32", path)
		}
		return protoreflect.ValueOfInt32(int32(n)), nil
	case protoreflect.Int64Kind, protoreflect.Sint64Kind, protoreflect.Sfixed64Kind:
		n, err := asInt(v)
		if err != nil {
			return protoreflect.Value{}, fmt.Errorf("%s: expected an int64", path)
		}
		return protoreflect.ValueOfInt64(n), nil
	case protoreflect.Uint32Kind, protoreflect.Fixed32Kind:
		n, err := asUint(v)
		if err != nil || n > math.MaxUint32 {
			return protoreflect.Value{}, fmt.Errorf("%s: expected a uint32", path)
		}
		return protoreflect.ValueOfUint32(uint32(n)), nil
	case protoreflect.Uint64Kind, protoreflect.Fixed64Kind:
		n, err := asUint(v)
		if err != nil {
			return protoreflect.Value{}, fmt.Errorf("%s: expected a uint64", path)
		}
		return protoreflect.ValueOfUint64(n), nil
	case protoreflect.FloatKind:
		n, err := asFloat(v)
		if err != nil {
			return protoreflect.Value{}, fmt.Errorf("%s: expected a float", path)
		}
		return protoreflect.ValueOfFloat32(float32(n)), nil
	case protoreflect.DoubleKind:
		n, err := asFloat(v)
		if err != nil {
			return protoreflect.Value{}, fmt.Errorf("%s: expected a double", path)
		}
		return protoreflect.ValueOfFloat64(n), nil
	default:
		return protoreflect.Value{}, fmt.Errorf("%s: unsupported kind", path)
	}
}

func asEnum(fd protoreflect.FieldDescriptor, v any) (protoreflect.EnumNumber, error) {
	if s, ok := v.(string); ok {
		value := fd.Enum().Values().ByName(protoreflect.Name(s))
		if value == nil {
			return 0, fmt.Errorf("unknown enum %s", s)
		}
		return value.Number(), nil
	}
	n, err := asInt(v)
	if err != nil || n < math.MinInt32 || n > math.MaxInt32 {
		return 0, fmt.Errorf("expected an enum number")
	}
	return protoreflect.EnumNumber(n), nil
}

func asBytes(v any) ([]byte, error) {
	if s, ok := v.(string); ok {
		out, err := base64.StdEncoding.DecodeString(s)
		if err != nil {
			return nil, fmt.Errorf("decode base64: %w", err)
		}
		return out, nil
	}
	items, ok := v.([]any)
	if !ok {
		return nil, fmt.Errorf("expected base64 or a byte array")
	}
	out := make([]byte, len(items))
	for i, item := range items {
		n, err := asInt(item)
		if err != nil || n < 0 || n > 255 {
			return nil, fmt.Errorf("byte %d", i)
		}
		out[i] = byte(n)
	}
	return out, nil
}

func asInt(v any) (int64, error) {
	n, ok := v.(float64)
	if !ok || math.Trunc(n) != n {
		return 0, fmt.Errorf("not an integer")
	}
	return int64(n), nil
}

func asUint(v any) (uint64, error) {
	n, err := asInt(v)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("not an unsigned integer")
	}
	return uint64(n), nil
}

func asFloat(v any) (float64, error) {
	n, ok := v.(float64)
	if !ok || math.IsNaN(n) || math.IsInf(n, 0) {
		return 0, fmt.Errorf("not a finite number")
	}
	return n, nil
}

func fixtureString(v any, fallback string) string {
	s, ok := v.(string)
	if !ok {
		return fallback
	}
	return s
}
