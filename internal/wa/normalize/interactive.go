package normalize

import (
	"encoding/json"
	"net/url"
	"regexp"

	"github.com/benalexb/zappaz-go/internal/jsutil"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

var currencyCode = regexp.MustCompile(`^[A-Z]{3}$`)

type mediaHeader interface {
	GetImageMessage() *waE2E.ImageMessage
	GetVideoMessage() *waE2E.VideoMessage
	GetDocumentMessage() *waE2E.DocumentMessage
}

// MessageContext returns the first context in the same order as the TypeScript helper.
func MessageContext(m *waE2E.Message) *waE2E.ContextInfo {
	if m == nil {
		return nil
	}
	if ctx := contextOf(interactiveTemplate(m)); ctx != nil {
		return ctx
	}
	if m.TemplateMessage != nil && m.TemplateMessage.ContextInfo != nil {
		return m.TemplateMessage.ContextInfo
	}
	if m.ButtonsMessage != nil && m.ButtonsMessage.ContextInfo != nil {
		return m.ButtonsMessage.ContextInfo
	}
	if m.ButtonsResponseMessage != nil && m.ButtonsResponseMessage.ContextInfo != nil {
		return m.ButtonsResponseMessage.ContextInfo
	}
	if m.ListMessage != nil && m.ListMessage.ContextInfo != nil {
		return m.ListMessage.ContextInfo
	}
	if m.ListResponseMessage != nil && m.ListResponseMessage.ContextInfo != nil {
		return m.ListResponseMessage.ContextInfo
	}
	if m.PollCreationMessage != nil && m.PollCreationMessage.ContextInfo != nil {
		return m.PollCreationMessage.ContextInfo
	}
	if m.PollCreationMessageV2 != nil && m.PollCreationMessageV2.ContextInfo != nil {
		return m.PollCreationMessageV2.ContextInfo
	}
	if m.PollCreationMessageV3 != nil && m.PollCreationMessageV3.ContextInfo != nil {
		return m.PollCreationMessageV3.ContextInfo
	}
	if m.AlbumMessage != nil && m.AlbumMessage.ContextInfo != nil {
		return m.AlbumMessage.ContextInfo
	}
	if m.GroupInviteMessage != nil && m.GroupInviteMessage.ContextInfo != nil {
		return m.GroupInviteMessage.ContextInfo
	}
	if m.ImageMessage != nil && m.ImageMessage.ContextInfo != nil {
		return m.ImageMessage.ContextInfo
	}
	if m.VideoMessage != nil && m.VideoMessage.ContextInfo != nil {
		return m.VideoMessage.ContextInfo
	}
	if m.AudioMessage != nil && m.AudioMessage.ContextInfo != nil {
		return m.AudioMessage.ContextInfo
	}
	if m.DocumentMessage != nil && m.DocumentMessage.ContextInfo != nil {
		return m.DocumentMessage.ContextInfo
	}
	if m.StickerMessage != nil && m.StickerMessage.ContextInfo != nil {
		return m.StickerMessage.ContextInfo
	}
	if m.ExtendedTextMessage != nil && m.ExtendedTextMessage.ContextInfo != nil {
		return m.ExtendedTextMessage.ContextInfo
	}
	if m.LocationMessage != nil && m.LocationMessage.ContextInfo != nil {
		return m.LocationMessage.ContextInfo
	}
	if m.LiveLocationMessage != nil && m.LiveLocationMessage.ContextInfo != nil {
		return m.LiveLocationMessage.ContextInfo
	}
	if m.ContactMessage != nil && m.ContactMessage.ContextInfo != nil {
		return m.ContactMessage.ContextInfo
	}
	if m.ContactsArrayMessage != nil && m.ContactsArrayMessage.ContextInfo != nil {
		return m.ContactsArrayMessage.ContextInfo
	}
	if m.TemplateButtonReplyMessage != nil && m.TemplateButtonReplyMessage.ContextInfo != nil {
		return m.TemplateButtonReplyMessage.ContextInfo
	}
	return nil
}

// InteractiveContent unwraps a template or buttons header into a plain media or text message.
func InteractiveContent(m *waE2E.Message) *waE2E.Message {
	content := NormalizeContent(m)
	if content == nil {
		content = &waE2E.Message{}
	}
	hydrated := hydratedTemplate(content)
	interactive := interactiveTemplate(content)
	buttons := content.ButtonsMessage
	list := content.ListMessage
	if hydrated == nil && interactive == nil && buttons == nil && list == nil {
		return content
	}
	header := headerMedia(content)
	if header != nil && header.GetImageMessage() != nil {
		return &waE2E.Message{ImageMessage: header.GetImageMessage()}
	}
	if header != nil && header.GetVideoMessage() != nil {
		return &waE2E.Message{VideoMessage: videoWithURL(header.GetVideoMessage())}
	}
	if header != nil && header.GetDocumentMessage() != nil {
		return &waE2E.Message{DocumentMessage: header.GetDocumentMessage()}
	}
	text := ""
	if value := headerText(hydrated, interactive, buttons, list); value != nil {
		text = *value
	}
	return &waE2E.Message{Conversation: proto.String(text)}
}

// NormalizeInteractive builds the public interactive object. None of the
// supported containers means nil.
func NormalizeInteractive(m *waE2E.Message) (*Interactive, *string) {
	if m == nil {
		return nil, nil
	}
	hydrated := hydratedTemplate(m)
	interactive := interactiveTemplate(m)
	buttons := m.ButtonsMessage
	list := m.ListMessage
	if hydrated == nil && interactive == nil && buttons == nil && list == nil {
		return nil, nil
	}
	var actions []InteractiveButton
	var payment *Payment
	for _, button := range buttons.GetButtons() {
		actions = append(actions, legacyButton(button))
	}
	for _, button := range hydrated.GetHydratedButtons() {
		if action, ok := hydratedButton(button); ok {
			actions = append(actions, action)
		}
	}
	for _, button := range interactive.GetNativeFlowMessage().GetButtons() {
		action, paid := nativeButton(button, payment != nil)
		if paid != nil && payment == nil {
			payment = paid
			continue
		}
		actions = append(actions, action)
	}
	if actions == nil {
		actions = []InteractiveButton{}
	}
	text := headerText(hydrated, interactive, buttons, list)
	title := interactiveTitle(hydrated, interactive, buttons, list)
	footer := interactiveFooter(hydrated, interactive, buttons, list)
	header := headerMedia(m)
	hasMedia := header != nil && (header.GetImageMessage() != nil || header.GetVideoMessage() != nil || header.GetDocumentMessage() != nil)
	hasList := list != nil && len(list.Sections) > 0
	if text == nil && title == nil && footer == nil && payment == nil && len(actions) == 0 && !hasList && !hasMedia {
		return nil, nil
	}
	out := &Interactive{Title: title, Footer: footer, Payment: payment, Buttons: actions}
	if list != nil {
		out.List = listBody(list)
	}
	return out, text
}

func legacyButton(button *waE2E.ButtonsMessage_Button) InteractiveButton {
	action := InteractiveButton{Kind: "unsupported", Text: "Ação não suportada"}
	if button == nil {
		return action
	}
	action.ID = button.ButtonID
	if button.ButtonText != nil {
		action.Kind = "reply"
		if button.ButtonText.DisplayText != nil {
			action.Text = *button.ButtonText.DisplayText
		}
	}
	return action
}

func hydratedButton(button *waE2E.HydratedTemplateButton) (InteractiveButton, bool) {
	if button == nil {
		return InteractiveButton{}, false
	}
	if urlButton := button.GetUrlButton(); urlButton != nil {
		link, ok := safeURL(deref(urlButton.URL))
		action := InteractiveButton{Kind: "unsupported", Text: "Abrir link"}
		if urlButton.DisplayText != nil {
			action.Text = *urlButton.DisplayText
		}
		if ok {
			action.Kind = "url"
			action.URL = &link
		}
		return action, true
	}
	if reply := button.GetQuickReplyButton(); reply != nil {
		action := InteractiveButton{Kind: "reply", ID: reply.ID}
		if reply.DisplayText != nil {
			action.Text = *reply.DisplayText
		}
		return action, true
	}
	if call := button.GetCallButton(); call != nil {
		action := InteractiveButton{Kind: "unsupported", Text: "Ligar"}
		if call.DisplayText != nil {
			action.Text = *call.DisplayText
		}
		return action, true
	}
	return InteractiveButton{}, false
}

func nativeButton(button *waE2E.InteractiveMessage_NativeFlowMessage_NativeFlowButton, paid bool) (InteractiveButton, *Payment) {
	unsupported := InteractiveButton{Kind: "unsupported", Text: "Ação não suportada"}
	if button == nil {
		return unsupported, nil
	}
	raw := deref(button.ButtonParamsJSON)
	if raw == "" {
		raw = "{}"
	}
	var payload any
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		return unsupported, nil
	}
	if button.GetName() == "review_and_pay" {
		if paid {
			return unsupported, nil
		}
		payment, ok := parsePayment(payload)
		if !ok {
			return unsupported, nil
		}
		return InteractiveButton{}, payment
	}
	display, id, urlValue, ok := parseNativeParams(payload)
	if !ok {
		return unsupported, nil
	}
	action := InteractiveButton{Text: display, ID: id}
	if button.GetName() == "cta_url" {
		if link, safe := safeURL(deref(urlValue)); safe {
			action.Kind = "url"
			action.URL = &link
			return action, nil
		}
	}
	if button.GetName() == "quick_reply" {
		action.Kind = "reply"
		return action, nil
	}
	action.Kind = "unsupported"
	return action, nil
}

func parseNativeParams(payload any) (display string, id, rawURL *string, ok bool) {
	object, isObject := payload.(map[string]any)
	if !isObject {
		return "", nil, nil, false
	}
	value, exists := object["display_text"]
	text, isString := value.(string)
	if !exists || !isString {
		return "", nil, nil, false
	}
	if value, exists = object["id"]; exists {
		textID, isString := value.(string)
		if !isString {
			return "", nil, nil, false
		}
		id = &textID
	}
	if value, exists = object["url"]; exists {
		textURL, isString := value.(string)
		if !isString {
			return "", nil, nil, false
		}
		rawURL = &textURL
	}
	return text, id, rawURL, true
}

func parsePayment(payload any) (*Payment, bool) {
	object, isObject := payload.(map[string]any)
	if !isObject {
		return nil, false
	}
	reference, ok := trimmedString(object["reference_id"])
	if !ok || reference == "" || !currencyCode.MatchString(stringField(object["currency"])) {
		return nil, false
	}
	amount, ok := object["total_amount"].(map[string]any)
	if !ok {
		return nil, false
	}
	value, ok := nonNegInt(amount["value"])
	if !ok {
		return nil, false
	}
	offset, ok := positiveInt(amount["offset"])
	if !ok {
		return nil, false
	}
	order, ok := object["order"].(map[string]any)
	if !ok {
		return nil, false
	}
	rawItems, ok := order["items"].([]any)
	if !ok {
		return nil, false
	}
	items := make([]PaymentItem, 0, len(rawItems))
	for _, raw := range rawItems {
		item, isObject := raw.(map[string]any)
		if !isObject {
			return nil, false
		}
		name, named := trimmedString(item["name"])
		quantity, counted := positiveInt(item["quantity"])
		if !named || name == "" || !counted {
			return nil, false
		}
		items = append(items, PaymentItem{Name: name, Quantity: quantity})
	}
	settings, ok := object["payment_settings"].([]any)
	if !ok {
		return nil, false
	}
	var pix string
	for _, raw := range settings {
		setting, isObject := raw.(map[string]any)
		if !isObject {
			return nil, false
		}
		if _, isString := setting["type"].(string); !isString {
			return nil, false
		}
		if setting["type"] != "pix_dynamic_code" || pix != "" {
			continue
		}
		code, isObject := setting["pix_dynamic_code"].(map[string]any)
		if !isObject {
			continue
		}
		trimmed, coded := trimmedString(code["code"])
		if coded && trimmed != "" {
			pix = trimmed
		}
	}
	if pix == "" {
		return nil, false
	}
	return &Payment{
		ReferenceID: reference,
		Currency:    stringField(object["currency"]),
		TotalAmount: PaymentAmount{Value: value, Offset: offset},
		Items:       items,
		PixCode:     pix,
	}, true
}

func safeURL(value string) (string, bool) {
	if value == "" {
		return "", false
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Opaque != "" {
		return "", false
	}
	return value, true
}

func hydratedTemplate(m *waE2E.Message) *waE2E.TemplateMessage_HydratedFourRowTemplate {
	if m == nil || m.TemplateMessage == nil {
		return nil
	}
	if m.TemplateMessage.HydratedTemplate != nil {
		return m.TemplateMessage.HydratedTemplate
	}
	return m.TemplateMessage.GetHydratedFourRowTemplate()
}

func interactiveTemplate(m *waE2E.Message) *waE2E.InteractiveMessage {
	if m == nil {
		return nil
	}
	if m.TemplateMessage != nil && m.TemplateMessage.GetInteractiveMessageTemplate() != nil {
		return m.TemplateMessage.GetInteractiveMessageTemplate()
	}
	return m.InteractiveMessage
}

func headerMedia(m *waE2E.Message) mediaHeader {
	if hydrated := hydratedTemplate(m); hydrated != nil {
		return hydrated
	}
	if interactive := interactiveTemplate(m); interactive != nil && interactive.Header != nil {
		return interactive.Header
	}
	if m != nil && m.ButtonsMessage != nil {
		return m.ButtonsMessage
	}
	return nil
}

func headerText(hydrated *waE2E.TemplateMessage_HydratedFourRowTemplate, interactive *waE2E.InteractiveMessage, buttons *waE2E.ButtonsMessage, list *waE2E.ListMessage) *string {
	if hydrated != nil && hydrated.HydratedContentText != nil {
		return hydrated.HydratedContentText
	}
	if interactive != nil && interactive.Body != nil && interactive.Body.Text != nil {
		return interactive.Body.Text
	}
	if buttons != nil && buttons.ContentText != nil {
		return buttons.ContentText
	}
	if list != nil && list.Description != nil {
		return list.Description
	}
	return nil
}

func interactiveTitle(hydrated *waE2E.TemplateMessage_HydratedFourRowTemplate, interactive *waE2E.InteractiveMessage, buttons *waE2E.ButtonsMessage, list *waE2E.ListMessage) *string {
	if hydrated != nil {
		if text, ok := hydrated.GetTitle().(*waE2E.TemplateMessage_HydratedFourRowTemplate_HydratedTitleText); ok {
			return &text.HydratedTitleText
		}
	}
	if interactive != nil && interactive.Header != nil && interactive.Header.Title != nil {
		return interactive.Header.Title
	}
	if buttons != nil {
		if text, ok := buttons.GetHeader().(*waE2E.ButtonsMessage_Text); ok {
			return &text.Text
		}
	}
	if list != nil && list.Title != nil {
		return list.Title
	}
	return nil
}

func interactiveFooter(hydrated *waE2E.TemplateMessage_HydratedFourRowTemplate, interactive *waE2E.InteractiveMessage, buttons *waE2E.ButtonsMessage, list *waE2E.ListMessage) *string {
	if hydrated != nil && hydrated.HydratedFooterText != nil {
		return hydrated.HydratedFooterText
	}
	if interactive != nil && interactive.Footer != nil && interactive.Footer.Text != nil {
		return interactive.Footer.Text
	}
	if buttons != nil && buttons.FooterText != nil {
		return buttons.FooterText
	}
	if list != nil && list.FooterText != nil {
		return list.FooterText
	}
	return nil
}

func listBody(list *waE2E.ListMessage) *InteractiveList {
	body := &InteractiveList{ButtonText: "Ver opções", Sections: []InteractiveSection{}}
	if list.ButtonText != nil {
		body.ButtonText = *list.ButtonText
	}
	for _, section := range list.Sections {
		item := InteractiveSection{Rows: []InteractiveRow{}}
		if section != nil {
			item.Title = section.Title
			for _, row := range section.Rows {
				line := InteractiveRow{}
				if row != nil {
					line.ID = row.RowID
					line.Title = deref(row.Title)
					line.Description = row.Description
				}
				item.Rows = append(item.Rows, line)
			}
		}
		body.Sections = append(body.Sections, item)
	}
	return body
}

func videoWithURL(video *waE2E.VideoMessage) *waE2E.VideoMessage {
	cloned, ok := proto.Clone(video).(*waE2E.VideoMessage)
	if !ok || cloned == nil {
		return video
	}
	if cloned.GetURL() == "" && cloned.GetStaticURL() != "" {
		cloned.URL = cloned.StaticURL
	}
	return cloned
}

func contextOf(m *waE2E.InteractiveMessage) *waE2E.ContextInfo {
	if m == nil {
		return nil
	}
	return m.ContextInfo
}

func trimmedString(value any) (string, bool) {
	text, ok := value.(string)
	if !ok {
		return "", false
	}
	return jsutil.Trim(text), true
}

func stringField(value any) string {
	text, _ := value.(string)
	return text
}

func nonNegInt(value any) (int64, bool) {
	number, ok := jsonInt(value)
	if !ok || number < 0 {
		return 0, false
	}
	return number, true
}

func positiveInt(value any) (int64, bool) {
	number, ok := jsonInt(value)
	if !ok || number <= 0 {
		return 0, false
	}
	return number, true
}

func jsonInt(value any) (int64, bool) {
	number, ok := value.(float64)
	if !ok || number != float64(int64(number)) {
		return 0, false
	}
	return int64(number), true
}
