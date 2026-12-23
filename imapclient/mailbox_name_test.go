package imapclient_test

import (
	"bufio"
	"fmt"
	"net"
	"strings"
	"testing"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// dialScripted connects a client to a server which advertises caps, accepts
// every command, and reports the command lines it receives.
func dialScripted(t *testing.T, caps string) (*imapclient.Client, <-chan string) {
	t.Helper()

	clientConn, serverConn := net.Pipe()
	lines := make(chan string, 16)
	go func() {
		defer serverConn.Close()
		fmt.Fprintf(serverConn, "* PREAUTH [CAPABILITY %v] ready\r\n", caps)
		br := bufio.NewReader(serverConn)
		for {
			line, err := br.ReadString('\n')
			if err != nil {
				return
			}
			tag, cmd, _ := strings.Cut(strings.TrimRight(line, "\r\n"), " ")
			lines <- cmd
			if enabled, ok := strings.CutPrefix(cmd, "ENABLE "); ok {
				fmt.Fprintf(serverConn, "* ENABLED %v\r\n", enabled)
			}
			fmt.Fprintf(serverConn, "%v OK done\r\n", tag)
		}
	}()

	client := imapclient.New(clientConn, nil)
	t.Cleanup(func() { client.Close() })
	if err := client.WaitGreeting(); err != nil {
		t.Fatalf("WaitGreeting() = %v", err)
	}
	return client, lines
}

func TestMailboxNameEncoding(t *testing.T) {
	const (
		utf7Cmd = `SELECT "Ann&AOk-e"`
		utf8Cmd = `SELECT "Année"`
	)
	tests := []struct {
		name   string
		caps   string
		enable imap.Cap
		want   string
	}{
		{name: "rev1", caps: "IMAP4rev1", want: utf7Cmd},
		// A server advertising both revisions behaves as an IMAP4rev1 server
		// until the client enables IMAP4rev2.
		{name: "rev1_rev2", caps: "IMAP4rev1 IMAP4rev2", want: utf7Cmd},
		{name: "rev1_rev2_enabled", caps: "IMAP4rev1 IMAP4rev2", enable: imap.CapIMAP4rev2, want: utf8Cmd},
		{name: "rev2", caps: "IMAP4rev2", want: utf8Cmd},
		{name: "utf8_accept", caps: "IMAP4rev1 ENABLE UTF8=ACCEPT", want: utf7Cmd},
		{name: "utf8_accept_enabled", caps: "IMAP4rev1 ENABLE UTF8=ACCEPT", enable: imap.CapUTF8Accept, want: utf8Cmd},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			client, lines := dialScripted(t, tc.caps)
			if tc.enable != "" {
				if _, err := client.Enable(tc.enable).Wait(); err != nil {
					t.Fatalf("Enable() = %v", err)
				}
				<-lines
			}
			if _, err := client.Select("Année", nil).Wait(); err != nil {
				t.Fatalf("Select() = %v", err)
			}
			if got := <-lines; got != tc.want {
				t.Errorf("sent %q, want %q", got, tc.want)
			}
		})
	}
}

func TestSearchCharset(t *testing.T) {
	tests := []struct {
		name   string
		caps   string
		enable imap.Cap
		want   string
	}{
		{name: "rev1", caps: "IMAP4rev1 LITERAL+", want: "SEARCH CHARSET UTF-8 SUBJECT {6+}"},
		{name: "rev1_rev2", caps: "IMAP4rev1 IMAP4rev2 LITERAL+", want: "SEARCH CHARSET UTF-8 SUBJECT {6+}"},
		{name: "rev1_rev2_enabled", caps: "IMAP4rev1 IMAP4rev2", enable: imap.CapIMAP4rev2, want: `SEARCH SUBJECT "Année"`},
		{name: "rev2", caps: "IMAP4rev2", want: `SEARCH SUBJECT "Année"`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			client, lines := dialScripted(t, tc.caps)
			if tc.enable != "" {
				if _, err := client.Enable(tc.enable).Wait(); err != nil {
					t.Fatalf("Enable() = %v", err)
				}
				<-lines
			}
			client.Search(&imap.SearchCriteria{
				Header: []imap.SearchCriteriaHeaderField{{Key: "Subject", Value: "Année"}},
			}, nil)
			if got := <-lines; got != tc.want {
				t.Errorf("sent %q, want %q", got, tc.want)
			}
		})
	}
}
