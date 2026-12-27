package wa

import "testing"

// An answer from the contact, or an earlier send, already told whatsmeow which form has the account.
func TestSendUsesLearnedNumber(t *testing.T) {
	short, long := phoneJID("541112345678"), phoneJID("5491112345678")
	for name, tc := range map[string]struct {
		lids      map[string]string
		want, old string
	}{
		"other form known": {map[string]string{long.String(): "888@lid"}, long.String(), short.String()},
		"given form known": {map[string]string{short.String(): "777@lid", long.String(): "888@lid"}, short.String(), ""},
		"nothing known":    {nil, short.String(), ""},
	} {
		t.Run(name, func(t *testing.T) {
			cli := &sendClient{lid: tc.lids}
			eng := sendEngine(t, "open", cli, &sendSink{}, nil, &sendForward{})
			res, err := eng.Send(t.Context(), "s", SendRequest{To: short, Content: textMessage("oi"), Type: "text"})
			if err != nil {
				t.Fatal(err)
			}
			if len(cli.sent) != 1 || cli.sent[0].to.String() != tc.want || res.Env.Key().RemoteJID != tc.want || res.Env.OldNumber != tc.old {
				t.Fatal(cli.sent, res.Env.Key(), res.Env.OldNumber)
			}
		})
	}
}
