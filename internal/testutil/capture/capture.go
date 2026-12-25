package capture

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
)

// Difference is one scalar that is not the same in both documents.
type Difference struct {
	Pointer  string
	Captured any
	Document any
}

// Compare reads both documents in step and returns every scalar that differs.
// A different shape is an error: keys, key order, array lengths and containers must match.
func Compare(captured, document []byte) ([]Difference, error) {
	w := walker{captured: newDecoder(captured), document: newDecoder(document)}
	if err := w.value(""); err != nil {
		return nil, err
	}
	for name, dec := range map[string]*json.Decoder{"captured": w.captured, "document": w.document} {
		if _, err := dec.Token(); !errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("%s has data after the first value", name)
		}
	}
	return w.found, nil
}

// IsText reports whether pointer names prose that may be translated.
func IsText(pointer string) bool {
	switch pointer[strings.LastIndex(pointer, "/")+1:] {
	case "title", "summary", "description":
		return true
	default:
		return false
	}
}

var portuguese = regexp.MustCompile(`(?i)[à-öø-ÿ]|sessao|_d[ao]_|\bsua_|\b(?:` +
	`adicionar|aguardando|ao|arquivo|atual|atualiza|atualizar|busca|buscar|cliente|comercial|como|completo|` +
	`conectar|contato|contatos|conversa|conversas|cria|criado|criar|da|das|de|dos|em|entrega|envia|enviar|` +
	`equipe|erro|etiqueta|etiquetas|foto|globais|grupo|grupos|identificador|lista|listar|mensagem|mensagens|` +
	`nome|omitir|os|ou|para|pela|pelo|podem|por|privacidade|promover|que|rebaixar|recurso|` +
	`remover|retorno|sair|segredo|sem|senha|servidor|somente|texto|um|uma|usa|vindas|` +
	`acesso|atingido|encontrad[ao]|excluir|falha|falhou|informe|invalid[ao]|limite|muitas|nenhuma?|negado|novamente|` +
	`obrigatori[ao]|salvar|telefone|tentativas|tente|usuario|valor|nao|foi|possivel|dados|conta|autorizad[ao]|bloquead[ao]|inexistente|fora)\b`)

// Portuguese returns the first Portuguese-looking text, with some context, or "".
// The words are ones that no English description or error message here uses. São Paulo is a name, not prose.
func Portuguese(document []byte) string {
	text := strings.ReplaceAll(string(document), "São Paulo", "")
	at := portuguese.FindStringIndex(text)
	if at == nil {
		return ""
	}
	return strings.ToValidUTF8(text[max(0, at[0]-40):min(len(text), at[1]+40)], "")
}

type walker struct {
	captured *json.Decoder
	document *json.Decoder
	found    []Difference
}

func newDecoder(raw []byte) *json.Decoder {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	return dec
}

func (w *walker) next(pointer string) (json.Token, json.Token, error) {
	a, err := w.captured.Token()
	if err != nil {
		return nil, nil, fmt.Errorf("%s: captured: %w", pointer, err)
	}
	b, err := w.document.Token()
	if err != nil {
		return nil, nil, fmt.Errorf("%s: document: %w", pointer, err)
	}
	return a, b, nil
}

func (w *walker) value(pointer string) error {
	a, b, err := w.next(pointer)
	if err != nil {
		return err
	}
	open, isOpen := a.(json.Delim)
	if _, other := b.(json.Delim); (isOpen || other) && a != b {
		return fmt.Errorf("%s: captured %v, document %v", pointer, a, b)
	}
	if !isOpen {
		if a != b {
			w.found = append(w.found, Difference{Pointer: pointer, Captured: a, Document: b})
		}
		return nil
	}
	for i := 0; w.captured.More() && w.document.More(); i++ {
		key := strconv.Itoa(i)
		if open == '{' {
			if key, err = w.key(pointer); err != nil {
				return err
			}
		}
		if err := w.value(pointer + "/" + key); err != nil {
			return err
		}
	}
	if a, b, err = w.next(pointer); err != nil {
		return err
	}
	if a != b {
		return fmt.Errorf("%s: captured has %v where the document has %v", pointer, a, b)
	}
	return nil
}

func (w *walker) key(pointer string) (string, error) {
	a, b, err := w.next(pointer)
	if err != nil {
		return "", err
	}
	if a != b {
		return "", fmt.Errorf("%s: captured key %v, document key %v", pointer, a, b)
	}
	key, _ := a.(string)
	return strings.NewReplacer("~", "~0", "/", "~1").Replace(key), nil
}
