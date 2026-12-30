package corpus

import (
	"bytes"
	"testing"

	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"google.golang.org/protobuf/proto"
)

func write(t *testing.T, seed uint64, n int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := Write(&buf, seed, n); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestWriteIsReproducible(t *testing.T) {
	t.Parallel()
	long := write(t, 1, 300)
	if !bytes.Equal(long, write(t, 1, 300)) {
		t.Fatal("the same seed gave another corpus")
	}
	if !bytes.HasPrefix(long, write(t, 1, 100)) {
		t.Fatal("a longer corpus does not start with the shorter one")
	}
	if bytes.Equal(long, write(t, 2, 300)) {
		t.Fatal("another seed gave the same corpus")
	}
}

func TestReadNeedsEnoughMessages(t *testing.T) {
	t.Parallel()
	data := write(t, 1, 10)
	if got, err := Read(bytes.NewReader(data), 4); err != nil || len(got) != 4 {
		t.Fatalf("got %d records, %v", len(got), err)
	}
	if _, err := Read(bytes.NewReader(data), 11); err == nil {
		t.Fatal("no error for a corpus that is too short")
	}
	if _, err := Read(bytes.NewReader(data[:len(data)-20]), 10); err == nil {
		t.Fatal("no error for a corpus that was cut off")
	}
}

// Both apps must get the same message: what whatsmeow's event becomes in zappaz-go has to be the WebMessageInfo and the
// key fields of the record, which is what zappaz-lite gets.
func TestEventKeepsTheRecord(t *testing.T) {
	t.Parallel()
	const n = 3000
	records, err := Read(bytes.NewReader(write(t, 1, n)), n)
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]int{}
	inGroups := 0
	for i, rec := range records {
		evt, err := rec.Event()
		if err != nil {
			t.Fatalf("record %d: %v", i, err)
		}
		env := normalize.FromLive(evt)
		var want waWeb.WebMessageInfo
		if err := proto.Unmarshal(rec.Info, &want); err != nil {
			t.Fatal(err)
		}
		if !proto.Equal(env.Info, &want) {
			t.Fatalf("record %d: got %v, want %v", i, env.Info, &want)
		}
		if env.RemoteJIDAlt != rec.RemoteJIDAlt || env.ParticipantAlt != rec.ParticipantAlt || env.AddressingMode != rec.AddressingMode {
			t.Fatalf("record %d: got %+v, want %+v", i, env, rec)
		}
		msg, err := normalize.Normalize("s", env, "")
		if err != nil {
			t.Fatalf("record %d: %v", i, err)
		}
		kinds[msg.Type]++
		if evt.Info.IsGroup {
			inGroups++
		}
	}
	for _, kind := range []string{"text", "image", "audio", "document", "location", "contact"} {
		if kinds[kind] == 0 {
			t.Errorf("no message of type %s in %v", kind, kinds)
		}
	}
	if len(kinds) != 6 {
		t.Errorf("unexpected types: %v", kinds)
	}
	if inGroups < n/5 || inGroups > n*2/5 {
		t.Errorf("%d of %d messages are in groups", inGroups, n)
	}
}
