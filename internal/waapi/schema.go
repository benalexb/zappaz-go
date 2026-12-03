package waapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/chat"
	"github.com/benalexb/zappaz-go/internal/outbound"
	"github.com/benalexb/zappaz-go/internal/validate"
)

// Field order follows server/src/modules/whatsapp-messages/schema.ts.
// Unknown keys are ignored. Null is not a missing key.

type baseInput struct {
	Number   string
	Mentions []string
	Quoted   string
	Delay    int
}

type textInput struct {
	baseInput
	Message     string
	Sign        *bool
	Name        *string
	LinkPreview bool
}

type mediaInput struct {
	baseInput
	Source   string
	FileName string
	Caption  string
	GIF      bool
	Voice    bool
}

type contactInput struct {
	baseInput
	Contact waContact
}

type waContact struct {
	FirstName    string
	LastName     string
	PhoneNumber  string
	DisplayName  *string
	Organization string
	URL          string
	Email        string
}

type locationInput struct {
	baseInput
	Latitude  *float64
	Longitude *float64
	Name      string
	Address   string
	URL       string
	Comment   string
}

func parseText(body map[string]any) (textInput, error) {
	var in textInput
	base, iss := parseBase(body)
	in.baseInput = base
	sign, signSet, signIss := takeBool(body, "signMessage")
	iss = append(iss, signIss...)
	if signSet && len(signIss) == 0 {
		in.Sign = &sign
	}
	name, nameSet, nameIss := takeString(body, "signatureName", false, 0, 0)
	iss = append(iss, nameIss...)
	if nameSet && len(nameIss) == 0 {
		trimmed, err := chat.ValidateSignatureName(name)
		if err != nil {
			iss = append(iss, issueList(err)...)
		} else {
			in.Name = &trimmed
		}
	}
	message, _, messageIss := takeString(body, "message", true, 1, 65536)
	iss = append(iss, messageIss...)
	in.Message = message
	preview, previewSet, previewIss := takeBool(body, "linkPreview")
	iss = append(iss, previewIss...)
	in.LinkPreview = true
	if previewSet && len(previewIss) == 0 {
		in.LinkPreview = preview
	}
	return in, invalid(iss)
}

func parseImage(body map[string]any, limits MediaLimits) (mediaInput, error) {
	in, iss := parseImageFields(body, limits)
	return in, invalid(iss)
}

func parseVideo(body map[string]any, limits MediaLimits) (mediaInput, error) {
	in, iss := parseImageFields(body, limits)
	gif, set, gifIss := takeBool(body, "gifPlayback")
	iss = append(iss, gifIss...)
	if set && len(gifIss) == 0 {
		in.GIF = gif
	}
	return in, invalid(iss)
}

func parseAudio(body map[string]any, limits MediaLimits) (mediaInput, error) {
	base, iss := parseBase(body)
	in := mediaInput{baseInput: base}
	source, sourceIss := takeSource(body, limits)
	iss = append(iss, sourceIss...)
	caption, captionSet, captionIss := takeString(body, "caption", false, 0, 4096)
	iss = append(iss, captionIss...)
	voice, set, voiceIss := takeBool(body, "asVoiceNote")
	iss = append(iss, voiceIss...)
	in.Source = source
	in.Caption = normalizeCaption(caption, captionSet && len(captionIss) == 0)
	if set && len(voiceIss) == 0 {
		in.Voice = voice
	}
	return in, invalid(iss)
}

func parseContact(body map[string]any) (contactInput, error) {
	var in contactInput
	base, iss := parseBase(body)
	in.baseInput = base
	obj, objIss := takeObject(body, "contact")
	iss = append(iss, objIss...)
	if obj == nil {
		return in, invalid(iss)
	}
	first, _, firstIss := takeString(obj, "firstName", true, 0, 0)
	iss = append(iss, prefixPath("contact", firstIss)...)
	last, _, lastIss := takeString(obj, "lastName", true, 0, 0)
	iss = append(iss, prefixPath("contact", lastIss)...)
	phone, _, phoneIss := takeString(obj, "phoneNumber", true, 0, 0)
	iss = append(iss, prefixPath("contact", phoneIss)...)
	display, displaySet, displayIss := takeString(obj, "displayName", false, 0, 0)
	iss = append(iss, prefixPath("contact", displayIss)...)
	org, _, orgIss := takeString(obj, "organization", false, 0, 0)
	iss = append(iss, prefixPath("contact", orgIss)...)
	url, _, urlIss := takeString(obj, "url", false, 0, 0)
	iss = append(iss, prefixPath("contact", urlIss)...)
	email, _, emailIss := takeString(obj, "email", false, 0, 0)
	iss = append(iss, prefixPath("contact", emailIss)...)
	in.Contact = waContact{FirstName: first, LastName: last, PhoneNumber: phone, Organization: org, URL: url, Email: email}
	if displaySet && len(displayIss) == 0 {
		in.Contact.DisplayName = &display
	}
	return in, invalid(iss)
}

func parseLocation(body map[string]any) (locationInput, error) {
	var in locationInput
	base, iss := parseBase(body)
	in.baseInput = base
	obj, objIss := takeObject(body, "location")
	iss = append(iss, objIss...)
	if obj == nil {
		return in, invalid(iss)
	}
	lat, latIss := takeFloat(obj, "degreesLatitude")
	iss = append(iss, prefixPath("location", latIss)...)
	lon, lonIss := takeFloat(obj, "degreesLongitude")
	iss = append(iss, prefixPath("location", lonIss)...)
	name, _, nameIss := takeString(obj, "name", false, 0, 0)
	iss = append(iss, prefixPath("location", nameIss)...)
	address, _, addressIss := takeString(obj, "address", false, 0, 0)
	iss = append(iss, prefixPath("location", addressIss)...)
	url, _, urlIss := takeString(obj, "url", false, 0, 0)
	iss = append(iss, prefixPath("location", urlIss)...)
	comment, _, commentIss := takeString(obj, "comment", false, 0, 0)
	iss = append(iss, prefixPath("location", commentIss)...)
	in.Latitude = lat
	in.Longitude = lon
	in.Name = name
	in.Address = address
	in.URL = url
	in.Comment = comment
	return in, invalid(iss)
}

func parseImageFields(body map[string]any, limits MediaLimits) (mediaInput, []apperr.Issue) {
	base, iss := parseBase(body)
	in := mediaInput{baseInput: base}
	source, sourceIss := takeSource(body, limits)
	iss = append(iss, sourceIss...)
	fileName, _, fileIss := takeString(body, "fileName", false, 0, 255)
	iss = append(iss, fileIss...)
	caption, captionSet, captionIss := takeString(body, "caption", false, 0, 4096)
	iss = append(iss, captionIss...)
	in.Source = source
	in.FileName = fileName
	in.Caption = normalizeCaption(caption, captionSet && len(captionIss) == 0)
	return in, iss
}

func parseBase(body map[string]any) (baseInput, []apperr.Issue) {
	var in baseInput
	var iss []apperr.Issue
	number, _, numberIss := takeString(body, "number", true, 1, 128)
	iss = append(iss, numberIss...)
	mentions, mentionIss := takeStringArray(body, "mentions", 128, 100)
	iss = append(iss, mentionIss...)
	quoted, _, quotedIss := takeString(body, "quoted", false, 0, 128)
	iss = append(iss, quotedIss...)
	delay, delaySet, delayIss := takeInt(body, "delay", 0, 10000)
	iss = append(iss, delayIss...)
	in.Number = number
	in.Mentions = mentions
	in.Quoted = quoted
	if delaySet && len(delayIss) == 0 {
		in.Delay = delay
	}
	return in, iss
}

func takeSource(data map[string]any, limits MediaLimits) (string, []apperr.Issue) {
	value, ok, iss := takeString(data, "source", true, 0, 0)
	if len(iss) > 0 || !ok {
		return "", iss
	}
	err := outbound.MediaSource(value, limits.MaxBase64Chars, limits.MaxFileBytes)
	if err == nil {
		return value, nil
	}
	code := "custom"
	var schemaErr *outbound.SchemaError
	if errors.As(err, &schemaErr) && schemaErr.Code != "" {
		code = schemaErr.Code
	}
	return "", []apperr.Issue{{Path: "source", Code: code, Message: err.Error()}}
}

func takeString(data map[string]any, key string, required bool, minLen, maxLen int) (string, bool, []apperr.Issue) {
	if _, exists := data[key]; !exists && !required {
		return "", false, nil
	}
	v := validate.New(data)
	field := v.String(key)
	if required {
		field = field.Required()
	} else {
		field = field.Optional()
	}
	if minLen > 0 {
		field = field.Min(minLen)
	}
	if maxLen > 0 {
		field = field.Max(maxLen)
	}
	value, ok := field.Value()
	if err := v.Err(); err != nil {
		return "", false, issueList(err)
	}
	return value, ok, nil
}

func takeInt(data map[string]any, key string, minN, maxN int) (int, bool, []apperr.Issue) {
	if _, exists := data[key]; !exists {
		return 0, false, nil
	}
	v := validate.New(data)
	value, ok := v.Int(key).Required().Min(minN).Max(maxN).Value()
	if err := v.Err(); err != nil {
		return 0, false, issueList(err)
	}
	if !ok {
		return 0, false, nil
	}
	return int(value), true, nil
}

func takeBool(data map[string]any, key string) (bool, bool, []apperr.Issue) {
	if _, exists := data[key]; !exists {
		return false, false, nil
	}
	v := validate.New(data)
	value, ok := v.Bool(key).Required().Value()
	if err := v.Err(); err != nil {
		return false, false, issueList(err)
	}
	return value, ok, nil
}

func takeStringArray(data map[string]any, key string, itemMax, maxItems int) ([]string, []apperr.Issue) {
	if _, exists := data[key]; !exists {
		return nil, nil
	}
	items, ok := data[key].([]any)
	if !ok {
		v := validate.New(data)
		v.Array(key).Required()
		return nil, issueList(v.Err())
	}
	var iss []apperr.Issue
	out := make([]string, 0, len(items))
	for i, item := range items {
		v := validate.New(map[string]any{"item": item})
		value, ok := v.String("item").Required().Max(itemMax).Value()
		if !ok {
			for _, issue := range issueList(v.Err()) {
				issue.Path = fmt.Sprintf("%s.%d", key, i)
				iss = append(iss, issue)
			}
			continue
		}
		out = append(out, value)
	}
	if len(items) > maxItems {
		v := validate.New(data)
		v.Array(key).Required().Max(maxItems)
		iss = append(iss, issueList(v.Err())...)
	}
	return out, iss
}

func takeObject(data map[string]any, key string) (map[string]any, []apperr.Issue) {
	raw, exists := data[key]
	if !exists {
		return nil, []apperr.Issue{{Path: key, Code: "invalid_type", Message: "Invalid input: expected object, received undefined"}}
	}
	if raw == nil {
		return nil, []apperr.Issue{{Path: key, Code: "invalid_type", Message: "Invalid input: expected object, received null"}}
	}
	obj, ok := raw.(map[string]any)
	if !ok {
		return nil, []apperr.Issue{{Path: key, Code: "invalid_type", Message: "Invalid input: expected object, received " + jsonType(raw)}}
	}
	return obj, nil
}

func takeFloat(data map[string]any, key string) (*float64, []apperr.Issue) {
	raw, exists := data[key]
	if !exists {
		return nil, nil
	}
	if raw == nil {
		return nil, []apperr.Issue{{Path: key, Code: "invalid_type", Message: "Invalid input: expected number, received null"}}
	}
	value, ok := asFloat(raw)
	if !ok {
		return nil, []apperr.Issue{{Path: key, Code: "invalid_type", Message: "Invalid input: expected number, received " + jsonType(raw)}}
	}
	return &value, nil
}

func asFloat(raw any) (float64, bool) {
	switch n := raw.(type) {
	case json.Number:
		value, err := n.Float64()
		if err != nil {
			return 0, false
		}
		return value, true
	case float64:
		return n, true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	default:
		return 0, false
	}
}

func jsonType(raw any) string {
	switch raw.(type) {
	case string:
		return "string"
	case bool:
		return "boolean"
	case float64, json.Number, int, int64:
		return "number"
	case []any:
		return "array"
	default:
		return "object"
	}
}

func prefixPath(parent string, iss []apperr.Issue) []apperr.Issue {
	for i := range iss {
		if iss[i].Path == "" {
			iss[i].Path = parent
			continue
		}
		iss[i].Path = parent + "." + iss[i].Path
	}
	return iss
}

func issueList(err error) []apperr.Issue {
	var app *apperr.Error
	if errors.As(err, &app) {
		return app.Issues
	}
	if err == nil {
		return nil
	}
	return []apperr.Issue{{Path: "", Code: "custom", Message: err.Error()}}
}

func invalid(iss []apperr.Issue) error {
	if len(iss) == 0 {
		return nil
	}
	return &apperr.Error{
		Status:  http.StatusBadRequest,
		Code:    apperr.CodeValidationError,
		Message: "Invalid request data",
		Issues:  iss,
	}
}

// Captions null, "null" and "undefined" are empty. An empty caption is not set on the proto.
func normalizeCaption(value string, present bool) string {
	if !present || value == "" || value == "null" || value == "undefined" {
		return ""
	}
	return value
}
