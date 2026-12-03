//go:build reference

package wa

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.mau.fi/whatsmeow/proto/waWeb"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
)

// TestBaileysJSONNameReference compares reachable whatsmeow fields with Baileys'
// WAProto.proto. Run with -tags reference. Without ZAPPAZ_TS_REF the test skips.
func TestBaileysJSONNameReference(t *testing.T) {
	root := os.Getenv("ZAPPAZ_TS_REF")
	if root == "" {
		t.Skip("ZAPPAZ_TS_REF unset")
	}
	body, err := os.ReadFile(filepath.Join(root, "node_modules", "baileys", "WAProto", "WAProto.proto"))
	if err != nil {
		t.Fatal(err)
	}
	parsed := parseBaileysMessages(string(body))
	if got := parsed["ContextInfo"]; len(got) != 1 || got[0][1] != "stanzaId" || got[0][4] != "remoteJid" || got[0][15] != "mentionedJid" {
		t.Fatalf("ContextInfo parse: %v", fieldSample(got))
	}
	if got := parsed["WebMessageInfo"]; len(got) != 1 || got[0][2] != "message" || got[0][6] != "messageC2STimestamp" {
		t.Fatalf("WebMessageInfo parse: %v", fieldSample(got))
	}
	baileysCount := map[string]int{}
	for name, msgs := range parsed {
		baileysCount[name] = len(msgs)
	}
	meowCount := map[string]int{}
	protoregistry.GlobalFiles.RangeFiles(func(fd protoreflect.FileDescriptor) bool {
		if strings.Contains(fd.Path(), "google/protobuf") {
			return true
		}
		countProtoMessages(fd.Messages(), meowCount)
		return true
	})
	seen := map[protoreflect.FullName]protoreflect.MessageDescriptor{}
	walkReachable((&waWeb.WebMessageInfo{}).ProtoReflect().Descriptor(), seen)
	compared := 0
	var bad []string
	for _, md := range seen {
		name := string(md.Name())
		if baileysCount[name] != 1 || meowCount[name] != 1 {
			continue
		}
		if strings.Contains(md.ParentFile().Path(), "google/protobuf") {
			continue
		}
		wantFields := parsed[name][0]
		fields := md.Fields()
		for i := 0; i < fields.Len(); i++ {
			fd := fields.Get(i)
			want, ok := wantFields[int(fd.Number())]
			if !ok {
				continue
			}
			compared++
			got := BaileysJSONName(fd.JSONName())
			if got != want {
				bad = append(bad, fmt.Sprintf("%s#%d json %s -> %s, baileys %s", name, fd.Number(), fd.JSONName(), got, want))
			}
		}
	}
	if compared == 0 {
		t.Fatal("no fields compared")
	}
	if len(bad) > 0 {
		shown := bad
		if len(shown) > 40 {
			shown = shown[:40]
		}
		t.Fatalf("compared %d fields, %d mismatches:\n%s", compared, len(bad), strings.Join(shown, "\n"))
	}
	t.Logf("compared %d fields", compared)
}

func fieldSample(msgs []map[int]string) string {
	if len(msgs) == 0 {
		return "missing"
	}
	return fmt.Sprintf("copies=%d field1=%q field2=%q field4=%q field6=%q field15=%q", len(msgs), msgs[0][1], msgs[0][2], msgs[0][4], msgs[0][6], msgs[0][15])
}

func countProtoMessages(ms protoreflect.MessageDescriptors, count map[string]int) {
	for i := 0; i < ms.Len(); i++ {
		md := ms.Get(i)
		count[string(md.Name())]++
		countProtoMessages(md.Messages(), count)
	}
}

func walkReachable(md protoreflect.MessageDescriptor, seen map[protoreflect.FullName]protoreflect.MessageDescriptor) {
	if md == nil {
		return
	}
	if _, ok := seen[md.FullName()]; ok {
		return
	}
	seen[md.FullName()] = md
	nested := md.Messages()
	for i := 0; i < nested.Len(); i++ {
		walkReachable(nested.Get(i), seen)
	}
	fields := md.Fields()
	for i := 0; i < fields.Len(); i++ {
		fd := fields.Get(i)
		if m := fd.Message(); m != nil {
			walkReachable(m, seen)
		}
		if fd.IsMap() {
			if m := fd.MapValue().Message(); m != nil {
				walkReachable(m, seen)
			}
		}
	}
}

type baileysFrame struct {
	kind   string
	fields map[int]string
}

type baileysScan struct {
	s           string
	i           int
	stack       []baileysFrame
	out         map[string][]map[int]string
	pendingKind string
	pendingName string
}

func parseBaileysMessages(src string) map[string][]map[int]string {
	p := &baileysScan{s: stripProtoComments(src), out: map[string][]map[int]string{}}
	p.parse()
	return p.out
}

func (p *baileysScan) parse() {
	for p.i < len(p.s) {
		p.skipSpace()
		if p.i >= len(p.s) {
			return
		}
		switch p.s[p.i] {
		case '{':
			p.openBlock()
		case '}':
			if len(p.stack) > 0 {
				p.stack = p.stack[:len(p.stack)-1]
			}
			p.pendingKind, p.pendingName = "", ""
			p.i++
		case '"':
			p.skipString()
		case '[':
			p.skipPair('[', ']')
		case '(':
			p.skipPair('(', ')')
		case ';', ',', '=', '<', '>':
			if p.s[p.i] == ';' {
				p.pendingKind, p.pendingName = "", ""
			}
			p.i++
		default:
			if p.s[p.i] >= '0' && p.s[p.i] <= '9' {
				_, _ = p.readNumber()
				continue
			}
			p.word()
		}
	}
}

func (p *baileysScan) openBlock() {
	kind := "block"
	var fields map[int]string
	if p.pendingKind != "" {
		kind = p.pendingKind
		if kind == "message" {
			fields = map[int]string{}
			p.out[p.pendingName] = append(p.out[p.pendingName], fields)
		}
	}
	p.stack = append(p.stack, baileysFrame{kind: kind, fields: fields})
	p.pendingKind, p.pendingName = "", ""
	p.i++
}

func (p *baileysScan) word() {
	ident, ok := p.readIdent()
	if !ok {
		p.i++
		return
	}
	switch ident {
	case "message", "enum", "oneof":
		name, ok := p.readIdent()
		if !ok {
			return
		}
		p.pendingKind, p.pendingName = ident, name
	case "map":
		p.skipMap()
		name, ok := p.readIdent()
		if !ok || p.peek() != '=' {
			return
		}
		p.i++
		num, ok := p.readNumber()
		if !ok {
			return
		}
		p.addField(name, num)
	case "syntax", "package", "import", "option", "reserved", "extensions":
		p.skipStatement()
	case "optional", "required", "repeated":
		first, ok := p.readIdent()
		if !ok {
			return
		}
		p.takeField(first)
	default:
		p.takeField(ident)
	}
}

func (p *baileysScan) takeField(first string) {
	p.consumeDots(first)
	name, ok := p.readIdent()
	if !ok || p.peek() != '=' {
		return
	}
	p.i++
	num, ok := p.readNumber()
	if !ok {
		return
	}
	p.addField(name, num)
}

func (p *baileysScan) consumeDots(string) {
	for {
		p.skipSpace()
		if p.i >= len(p.s) || p.s[p.i] != '.' {
			return
		}
		p.i++
		if _, ok := p.readIdent(); !ok {
			return
		}
	}
}

func (p *baileysScan) addField(name string, num int) {
	for i := len(p.stack) - 1; i >= 0; i-- {
		switch p.stack[i].kind {
		case "enum", "block":
			return
		case "message":
			p.stack[i].fields[num] = name
			return
		}
	}
}

func (p *baileysScan) skipMap() {
	p.skipSpace()
	if p.i >= len(p.s) || p.s[p.i] != '<' {
		return
	}
	for p.i < len(p.s) && p.s[p.i] != '>' {
		p.i++
	}
	if p.i < len(p.s) {
		p.i++
	}
}

func (p *baileysScan) skipStatement() {
	for p.i < len(p.s) && p.s[p.i] != ';' && p.s[p.i] != '{' && p.s[p.i] != '}' {
		if p.s[p.i] == '"' {
			p.skipString()
			continue
		}
		p.i++
	}
}

func (p *baileysScan) skipPair(open, close byte) {
	if p.i >= len(p.s) || p.s[p.i] != open {
		return
	}
	depth := 1
	p.i++
	for p.i < len(p.s) && depth > 0 {
		switch p.s[p.i] {
		case '"':
			p.skipString()
		case open:
			depth++
			p.i++
		case close:
			depth--
			p.i++
		default:
			p.i++
		}
	}
}

func (p *baileysScan) skipString() {
	if p.i >= len(p.s) || p.s[p.i] != '"' {
		return
	}
	p.i++
	for p.i < len(p.s) {
		if p.s[p.i] == '\\' && p.i+1 < len(p.s) {
			p.i += 2
			continue
		}
		if p.s[p.i] == '"' {
			p.i++
			return
		}
		p.i++
	}
}

func (p *baileysScan) readIdent() (string, bool) {
	p.skipSpace()
	if p.i >= len(p.s) || !isIdentStart(p.s[p.i]) {
		return "", false
	}
	start := p.i
	p.i++
	for p.i < len(p.s) && isIdentCont(p.s[p.i]) {
		p.i++
	}
	return p.s[start:p.i], true
}

func (p *baileysScan) readNumber() (int, bool) {
	p.skipSpace()
	if p.i >= len(p.s) || p.s[p.i] < '0' || p.s[p.i] > '9' {
		return 0, false
	}
	n := 0
	for p.i < len(p.s) && p.s[p.i] >= '0' && p.s[p.i] <= '9' {
		n = n*10 + int(p.s[p.i]-'0')
		p.i++
	}
	return n, true
}

func (p *baileysScan) peek() byte {
	p.skipSpace()
	if p.i >= len(p.s) {
		return 0
	}
	return p.s[p.i]
}

func (p *baileysScan) skipSpace() {
	for p.i < len(p.s) {
		switch p.s[p.i] {
		case ' ', '\n', '\t', '\r':
			p.i++
		default:
			return
		}
	}
}

func isIdentStart(c byte) bool {
	return c == '_' || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')
}

func isIdentCont(c byte) bool {
	return isIdentStart(c) || (c >= '0' && c <= '9')
}

func stripProtoComments(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		if s[i] == '"' {
			j := i + 1
			for j < len(s) {
				if s[j] == '\\' && j+1 < len(s) {
					j += 2
					continue
				}
				if s[j] == '"' {
					j++
					break
				}
				j++
			}
			b.WriteString(s[i:j])
			i = j
			continue
		}
		if i+1 < len(s) && s[i] == '/' && s[i+1] == '/' {
			for i < len(s) && s[i] != '\n' {
				i++
			}
			continue
		}
		if i+1 < len(s) && s[i] == '/' && s[i+1] == '*' {
			i += 2
			for i+1 < len(s) && (s[i] != '*' || s[i+1] != '/') {
				i++
			}
			if i+1 < len(s) {
				i += 2
			}
			b.WriteByte(' ')
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}
