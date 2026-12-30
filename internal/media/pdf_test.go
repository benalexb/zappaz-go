package media

import (
	"bytes"
	"compress/zlib"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/limits"
	"github.com/benalexb/zappaz-go/internal/logging"
)

// passwordPDF opens with "secret". CI runs these tests in the image, where there are no files next to them.
//
//go:embed testdata/password.pdf
var passwordPDF []byte

// pdfBytes builds a PDF with one page for each content stream.
func pdfBytes(t *testing.T, title string, contents ...string) []byte {
	t.Helper()
	var kids strings.Builder
	for i := range contents {
		fmt.Fprintf(&kids, "%d 0 R ", 5+2*i)
	}
	objects := []string{
		"<</Type/Catalog/Pages 2 0 R>>",
		fmt.Sprintf("<</Type/Pages/Kids[%s]/Count %d>>", kids.String(), len(contents)),
		"<</Type/Font/Subtype/Type1/BaseFont/Helvetica/Encoding/WinAnsiEncoding>>",
		"<</Title(" + title + ")>>",
	}
	for i, content := range contents {
		var packed bytes.Buffer
		w := zlib.NewWriter(&packed)
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		objects = append(objects,
			fmt.Sprintf("<</Type/Page/Parent 2 0 R/MediaBox[0 0 200000 200000]/Resources<</Font<</F1 3 0 R>>>>/Contents %d 0 R>>", 6+2*i),
			fmt.Sprintf("<</Length %d/Filter/FlateDecode>>stream\n%s\nendstream", packed.Len(), packed.String()))
	}
	var out, xref bytes.Buffer
	out.WriteString("%PDF-1.4\n")
	for i, object := range objects {
		fmt.Fprintf(&xref, "%010d 00000 n \n", out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", i+1, object)
	}
	start := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n%strailer<</Size %d/Root 1 0 R/Info 4 0 R>>\nstartxref\n%d\n%%%%EOF",
		len(objects)+1, xref.String(), len(objects)+1, start)
	return out.Bytes()
}

func pdfLine(text string) string { return "BT /F1 12 Tf 72 700 Td (" + text + ") Tj ET" }

func needPDFTools(t *testing.T) {
	t.Helper()
	for _, bin := range []string{"pdftotext", "pdfinfo"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skip(bin + " is not installed")
		}
	}
}

func TestViewPDF(t *testing.T) {
	needPDFTools(t)
	read := func(body []byte) (View, error) { return viewPDF(t.Context(), bytes.NewReader(body)) }

	view, err := read(pdfBytes(t, "Prices", pdfLine("Total: 10"), pdfLine("Ol\xe1, a\xe7\xe3o")))
	if err != nil || view.Text != "Total: 10\n\n\nOlá, ação" || view.Pages != 2 || view.Truncated || !view.PDF {
		t.Fatalf("%v %+v", err, view)
	}
	if view, err = read(pdfBytes(t, "scan", "", "")); err != nil || view.Text != "" || view.Pages != 2 || view.Truncated {
		t.Fatalf("no text: %v %+v", err, view)
	}

	// The author chose the title. A second count in it makes the real one unknown.
	if view, err = read(pdfBytes(t, `x\nPages: 99`, pdfLine("a"))); err != nil || view.Text != "a" || view.Pages != 0 {
		t.Fatalf("title: %v %+v", err, view)
	}

	var long strings.Builder
	long.WriteString("BT /F1 12 Tf ")
	for i := range 2_000 {
		fmt.Fprintf(&long, "1 0 0 1 10 %d Tm (%s) Tj ", 199_000-20*i, strings.Repeat("\xe9", 30))
	}
	view, err = read(pdfBytes(t, "long", long.String()+"ET"))
	if err != nil || !view.Truncated || view.Pages != 1 || len(view.Text) > maxViewText || len(view.Text) < maxViewText-100 || strings.Trim(view.Text, "é\n") != "" {
		t.Fatalf("long: %v %d %v", err, len(view.Text), view.Truncated)
	}

	for name, body := range map[string][]byte{"empty": nil, "text": []byte("not a PDF"), "cut": []byte("%PDF-1.4\n1 0 obj"), "password": passwordPDF} {
		if _, err := read(body); !errors.Is(err, ErrNotViewable) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestViewPDFChinese(t *testing.T) {
	needPDFTools(t)
	if _, err := os.Stat("/usr/share/poppler/cMap"); err != nil {
		t.Skip("poppler-data is not installed")
	}
	// Chinese in a font that relies on the character maps of poppler-data.
	view, err := viewPDF(t.Context(), strings.NewReader("%PDF-1.4\n1 0 obj\n<</Type/Catalog/Pages 2 0 R>>\nendobj\n2 0 obj\n<</Type/Pages/Kids[3 0 R]/Count 1>>\nendobj\n"+
		"3 0 obj\n<</Type/Page/Parent 2 0 R/MediaBox[0 0 612 792]/Resources<</Font<</F1 5 0 R>>>>/Contents 4 0 R>>\nendobj\n"+
		"4 0 obj\n<</Length 42>>stream\nBT /F1 12 Tf 72 700 Td <D6D0CEC4> Tj ET    \nendstream\nendobj\n"+
		"5 0 obj\n<</Type/Font/Subtype/Type0/BaseFont/STSong-Light/Encoding/GBK-EUC-H/DescendantFonts[6 0 R]>>\nendobj\n"+
		"6 0 obj\n<</Type/Font/Subtype/CIDFontType0/BaseFont/STSong-Light/CIDSystemInfo<</Registry(Adobe)/Ordering(GB1)/Supplement 2>>/DW 1000>>\nendobj\n"+
		"trailer<</Root 1 0 R>>\n%%EOF"))
	if err != nil || view.Text != "中文" {
		t.Fatalf("Chinese: %v %+v", err, view)
	}
}

// Without the memory limit, pdftotext takes gigabytes for the letters of this one page.
func TestViewPDFMemory(t *testing.T) {
	needPDFTools(t)
	if exec.CommandContext(t.Context(), "sh", "-c", "ulimit -v 524288").Run() != nil {
		t.Skip("this system cannot limit the memory of a process")
	}
	var page strings.Builder
	page.WriteString("BT /F1 12 Tf ")
	for i := range 1_000_000 {
		fmt.Fprintf(&page, "1 0 0 1 %d %d Tm (abcdefghij) Tj ", i%1000*100, i/1000*20)
	}
	start := time.Now()
	_, err := viewPDF(t.Context(), bytes.NewReader(pdfBytes(t, "bomb", page.String()+"ET")))
	// Not the timeout: the limit has to end it.
	if !errors.Is(err, ErrNotViewable) || !errors.Is(err, errToolFailed) {
		t.Fatal(err, time.Since(start))
	}
}

func TestPageCount(t *testing.T) {
	for info, want := range map[string]int{
		"Title: a\nPages:          12\nEncrypted: no\n": 12, "": 0, "Pages: 1\nPages: 99\n": 0, "Pages: 99999999999999999999\n": 0, "Title: Pages: 3\n": 0,
	} {
		if got := pageCount([]byte(info)); got != want {
			t.Errorf("%q: %d", info, got)
		}
	}
}

func TestViewPDFWithoutTools(t *testing.T) {
	logs := logging.Capture(t)
	t.Setenv("PATH", t.TempDir())
	if _, err := viewPDF(t.Context(), strings.NewReader("%PDF-1.4")); !errors.Is(err, ErrPDFToolsMissing) {
		t.Fatal(err)
	}
	if !strings.Contains(logs.String(), "poppler-utils is not installed") {
		t.Fatal(logs.String())
	}
}

func TestViewPDFWaits(t *testing.T) {
	release, ok := limits.AcquireView(t.Context())
	if !ok {
		t.Fatal("no slot")
	}
	defer release()
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	// The file is not copied while the call waits.
	body := strings.NewReader("%PDF-1.4")
	_, err := viewPDF(ctx, body)
	if body.Len() != 8 {
		t.Fatal(body.Len())
	}
	mustApp(t, err, http.StatusTooManyRequests, apperr.CodeRateLimited, "Resource capacity exceeded; retry later")
}

// The caller went away, which says nothing about the file.
func TestViewPDFCanceled(t *testing.T) {
	needPDFTools(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for range 20 { // the free slot and the end of ctx are both ready, and either can win
		if _, err := viewPDF(ctx, bytes.NewReader(pdfBytes(t, "", pdfLine("a")))); err == nil || errors.Is(err, ErrNotViewable) {
			t.Fatal(err)
		}
	}
}

func TestViewPDFDocument(t *testing.T) {
	needPDFTools(t)
	row := insertMedia(t, "document", nil, strPtr("local"), strPtr("k1"))
	if _, err := row.pool.Exec(t.Context(), `UPDATE wa_message_media SET mime_type = 'application/pdf' WHERE id = $1`, row.mediaID); err != nil {
		t.Fatal(err)
	}
	store := newMemStore("local")
	store.objs = map[string][]byte{"k1": pdfBytes(t, "", pdfLine("Invoice 7"))}
	view, err := row.service(store, 1<<20, nil).View(t.Context(), row.sessionID, row.conversationID, row.mediaID, "document")
	if err != nil || view.Text != "Invoice 7" || view.Pages != 1 {
		t.Fatalf("%v %+v", err, view)
	}
}
