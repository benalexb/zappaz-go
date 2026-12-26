package sessions

import (
	"net/http"
	"regexp"
	"strconv"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/jsutil"
	"github.com/benalexb/zappaz-go/internal/validate"
)

var (
	pagePattern = regexp.MustCompile(`^[1-9]\d{0,4}$`)
	sizePattern = regexp.MustCompile(`^[1-9]\d{0,2}$`)
	linePattern = regexp.MustCompile(`^[^\r\n]*$`)
)

// Caller is the authenticated user. ScopeSession is set for a session-scoped API key.
type Caller struct {
	UserID       string
	Role         string
	ScopeSession string
}

type createInput struct {
	Enabled        bool
	DisplayName    string
	HasDisplayName bool
	Config         configInput
}

type configInput struct {
	SyncFullHistory      bool
	MarkOnlineOnConnect  bool
	IgnoreGroups         bool
	ClientConnectionName string
	HasClientName        bool
	RejectCalls          bool
	MessageOnCall        string
	HasMessageOnCall     bool
	SignatureEnabled     bool
	SignatureName        string
}

type updateInput struct {
	HasEnabled       bool
	Enabled          bool
	HasDisplayName   bool
	DisplayName      string
	HasConfig        bool
	SyncFullHistory  *bool
	MarkOnline       *bool
	IgnoreGroups     *bool
	ClientName       *string
	RejectCalls      *bool
	MessageOnCall    *string
	HasMessageOnCall bool
	SignatureEnabled *bool
	SignatureName    *string
}

type listQuery struct {
	Archived bool
	Page     string
	PageSize string
	Offset   int32
	Limit    int32
}

func parseCreate(body map[string]any) (createInput, error) {
	v := validate.New(body)
	enabled, hasEnabled := v.Bool("enabled").Optional().Value()
	name, hasName := v.String("displayName").Optional().Max(100).Value()
	raw, exists := body["config"]
	cfgMap, cfgOK := raw.(map[string]any)
	if !exists || raw == nil || !cfgOK {
		v.String("config").Required()
	}
	if err := v.Err(); err != nil {
		return createInput{}, err
	}
	var in createInput
	in.Enabled = true
	if hasEnabled {
		in.Enabled = enabled
	}
	in.HasDisplayName = hasName
	in.DisplayName = name
	if !cfgOK {
		return createInput{}, v.Err()
	}
	cfg, err := parseConfig(cfgMap, true)
	if err != nil {
		return createInput{}, err
	}
	in.Config = cfg
	if cfg.SignatureEnabled && jsutil.Trim(cfg.SignatureName) == "" {
		return createInput{}, apperr.New(http.StatusBadRequest, apperr.CodeSignatureNameRequired, "Enter a name to turn on the signature")
	}
	return in, nil
}

func parseUpdate(body map[string]any) (updateInput, error) {
	v := validate.New(body)
	v.Strict("enabled", "displayName", "config")
	enabled, hasEnabled := v.Bool("enabled").Optional().Value()
	name, hasName := v.String("displayName").Optional().Max(100).Value()
	raw, exists := body["config"]
	if exists && raw == nil {
		v.String("config").Optional()
	}
	cfgMap, cfgOK := raw.(map[string]any)
	if exists && raw != nil && !cfgOK {
		v.String("config").Required()
	}
	if err := v.Err(); err != nil {
		return updateInput{}, err
	}
	var in updateInput
	in.HasEnabled = hasEnabled
	in.Enabled = enabled
	in.HasDisplayName = hasName
	in.DisplayName = name
	if !exists || !cfgOK {
		return in, nil
	}
	cfg, err := parseConfig(cfgMap, false)
	if err != nil {
		return updateInput{}, err
	}
	in.HasConfig = true
	if _, ok := cfgMap["syncFullHistory"]; ok {
		in.SyncFullHistory = &cfg.SyncFullHistory
	}
	if _, ok := cfgMap["markOnlineOnConnect"]; ok {
		in.MarkOnline = &cfg.MarkOnlineOnConnect
	}
	if _, ok := cfgMap["ignoreGroups"]; ok {
		in.IgnoreGroups = &cfg.IgnoreGroups
	}
	if _, ok := cfgMap["clientConnectionName"]; ok {
		in.ClientName = &cfg.ClientConnectionName
	}
	if _, ok := cfgMap["rejectCalls"]; ok {
		in.RejectCalls = &cfg.RejectCalls
	}
	if _, ok := cfgMap["messageOnCall"]; ok {
		in.HasMessageOnCall = true
		in.MessageOnCall = &cfg.MessageOnCall
	}
	if _, ok := cfgMap["signatureEnabled"]; ok {
		in.SignatureEnabled = &cfg.SignatureEnabled
	}
	if _, ok := cfgMap["signatureName"]; ok {
		in.SignatureName = &cfg.SignatureName
	}
	return in, nil
}

func parseConfig(body map[string]any, defaults bool) (configInput, error) {
	v := validate.New(body)
	signOn, hasSignOn := v.Bool("signatureEnabled").Optional().Value()
	signName, hasSignName := v.String("signatureName").Optional().Value()
	onCall, hasOnCall := v.String("messageOnCall").Optional().Max(4096).Value()
	reject, hasReject := v.Bool("rejectCalls").Optional().Value()
	ignore, hasIgnore := v.Bool("ignoreGroups").Optional().Value()
	sync, hasSync := v.Bool("syncFullHistory").Optional().Value()
	online, hasOnline := v.Bool("markOnlineOnConnect").Optional().Value()
	clientName, hasClient := v.String("clientConnectionName").Optional().Max(100).Value()
	if defaults {
		if !hasSignOn {
			v.Bool("signatureEnabled").Optional()
		}
		if !hasSignName {
			v.String("signatureName").Optional()
		}
	}
	if err := v.Err(); err != nil {
		return configInput{}, err
	}
	if hasSignName {
		signName = jsutil.Trim(signName)
		if jsutil.LenUTF16(signName) > 100 || !linePattern.MatchString(signName) {
			return configInput{}, signatureNameError(signName)
		}
	}
	var cfg configInput
	if hasSignOn {
		cfg.SignatureEnabled = signOn
	}
	if hasSignName {
		cfg.SignatureName = signName
	}
	cfg.HasMessageOnCall = hasOnCall
	cfg.MessageOnCall = onCall
	if hasReject {
		cfg.RejectCalls = reject
	}
	if hasIgnore {
		cfg.IgnoreGroups = ignore
	}
	if hasSync {
		cfg.SyncFullHistory = sync
	}
	if hasOnline {
		cfg.MarkOnlineOnConnect = online
	}
	cfg.HasClientName = hasClient
	if hasClient {
		cfg.ClientConnectionName = clientName
	} else if defaults {
		cfg.ClientConnectionName = "ZappaZ"
		cfg.HasClientName = true
	}
	return cfg, nil
}

func signatureNameError(name string) error {
	if !linePattern.MatchString(name) {
		return &apperr.Error{
			Status: http.StatusBadRequest, Code: apperr.CodeValidationError, Message: "Invalid request data",
			Issues: []apperr.Issue{{Path: "signatureName", Code: "invalid_string", Message: "Use a single line for the signature"}},
		}
	}
	return &apperr.Error{
		Status: http.StatusBadRequest, Code: apperr.CodeValidationError, Message: "Invalid request data",
		Issues: []apperr.Issue{{Path: "signatureName", Code: "too_big", Message: "Too big: expected string to have <=100 characters"}},
	}
}

func ParseList(values map[string][]string, has func(string) bool) (listQuery, error) {
	page, size, archived := "1", "100", "false"
	if has("page") {
		page = first(values["page"])
	}
	if has("pageSize") {
		size = first(values["pageSize"])
	}
	if has("archived") {
		archived = first(values["archived"])
	}
	v := validate.New(map[string]any{"page": page, "pageSize": size, "archived": archived})
	v.String("archived").Required().Enum("true", "false")
	pn := pageNumber(v, "page", page, pagePattern, 10000)
	sn := pageNumber(v, "pageSize", size, sizePattern, 100)
	if err := v.Err(); err != nil {
		return listQuery{}, err
	}
	// page is at most 10000 and pageSize at most 100, so the product fits in int32.
	offset := int32((pn - 1) * sn)                                                                                    //nolint:gosec // bounds checked above
	return listQuery{Archived: archived == "true", Page: page, PageSize: size, Offset: offset, Limit: int32(sn)}, nil //nolint:gosec // pageSize <= 100
}

// pageNumber checks both rules of zappaz-lite even when the first fails, as zod does: "abc" breaks the two, "0" only the pattern.
func pageNumber(v *validate.V, key, raw string, pattern *regexp.Regexp, limit float64) int {
	v.String(key).Required().Pattern(pattern, "")
	n, err := strconv.ParseFloat(raw, 64)
	if raw != "" && (err != nil || !(n <= limit)) { // JavaScript reads "" as 0, and NaN is within no limit
		v.Custom(key, "Invalid input")
	}
	return int(n)
}

func first(v []string) string {
	if len(v) == 0 {
		return ""
	}
	return v[0]
}

func blankSignature(enabled bool, name string) bool {
	return enabled && jsutil.Trim(name) == ""
}
