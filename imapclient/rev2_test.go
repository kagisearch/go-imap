package imapclient_test

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"testing"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// dialScripted connects a client to a server which advertises caps, accepts
// every command, and reports the commands it receives, literals included.
func dialScripted(t *testing.T, caps string) (*imapclient.Client, <-chan string) {
	t.Helper()

	clientConn, serverConn := net.Pipe()
	cmds := make(chan string, 16)
	go func() {
		defer serverConn.Close()
		fmt.Fprintf(serverConn, "* PREAUTH [CAPABILITY %v] ready\r\n", caps)
		br := bufio.NewReader(serverConn)
		for {
			line, err := readCommand(br, serverConn)
			if err != nil {
				return
			}
			tag, cmd, _ := strings.Cut(line, " ")
			cmds <- cmd
			if strings.HasPrefix(cmd, "ENABLE ") {
				fmt.Fprintf(serverConn, "* ENABLED %v\r\n", strings.TrimPrefix(cmd, "ENABLE "))
			}
			fmt.Fprintf(serverConn, "%v OK done\r\n", tag)
		}
	}()

	client := imapclient.New(clientConn, nil)
	t.Cleanup(func() { client.Close() })
	if err := client.WaitGreeting(); err != nil {
		t.Fatalf("WaitGreeting() = %v", err)
	}
	return client, cmds
}

// readCommand reads a command along with its literals, asking for the
// synchronizing ones.
func readCommand(br *bufio.Reader, w io.Writer) (string, error) {
	var sb strings.Builder
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			return "", err
		}
		line = strings.TrimSuffix(line, "\r\n")
		sb.WriteString(line)

		i := strings.LastIndexByte(line, '{')
		if i < 0 || !strings.HasSuffix(line, "}") {
			return sb.String(), nil
		}
		size := line[i+1 : len(line)-1]
		if !strings.HasSuffix(size, "+") {
			fmt.Fprint(w, "+ go ahead\r\n")
		}
		n, err := strconv.Atoi(strings.TrimSuffix(size, "+"))
		if err != nil {
			return "", err
		}
		b := make([]byte, n)
		if _, err := io.ReadFull(br, b); err != nil {
			return "", err
		}
		sb.WriteString("\r\n")
		sb.Write(b)
	}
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
			client, cmds := dialScripted(t, tc.caps)
			if tc.enable != "" {
				if _, err := client.Enable(tc.enable).Wait(); err != nil {
					t.Fatalf("Enable() = %v", err)
				}
				<-cmds
			}
			if _, err := client.Select("Année", nil).Wait(); err != nil {
				t.Fatalf("Select() = %v", err)
			}
			if got := <-cmds; got != tc.want {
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
		{name: "rev1", caps: "IMAP4rev1", want: "SEARCH CHARSET UTF-8 SUBJECT {6}\r\nAnnée"},
		{name: "rev1_literal_plus", caps: "IMAP4rev1 LITERAL+", want: "SEARCH CHARSET UTF-8 SUBJECT {6+}\r\nAnnée"},
		// IMAP4rev2 includes LITERAL-, but isn't enabled yet
		{name: "rev1_rev2", caps: "IMAP4rev1 IMAP4rev2", want: "SEARCH CHARSET UTF-8 SUBJECT {6}\r\nAnnée"},
		{name: "rev1_rev2_literal_minus", caps: "IMAP4rev1 IMAP4rev2 LITERAL-", want: "SEARCH CHARSET UTF-8 SUBJECT {6+}\r\nAnnée"},
		{name: "rev1_rev2_enabled", caps: "IMAP4rev1 IMAP4rev2", enable: imap.CapIMAP4rev2, want: `SEARCH SUBJECT "Année"`},
		{name: "rev2", caps: "IMAP4rev2", want: `SEARCH SUBJECT "Année"`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			client, cmds := dialScripted(t, tc.caps)
			if tc.enable != "" {
				if _, err := client.Enable(tc.enable).Wait(); err != nil {
					t.Fatalf("Enable() = %v", err)
				}
				<-cmds
			}
			_, err := client.Search(&imap.SearchCriteria{
				Header: []imap.SearchCriteriaHeaderField{{Key: "Subject", Value: "Année"}},
			}, nil).Wait()
			if err != nil {
				t.Fatalf("Search() = %v", err)
			}
			if got := <-cmds; got != tc.want {
				t.Errorf("sent %q, want %q", got, tc.want)
			}
		})
	}
}

func TestAppendLiteral(t *testing.T) {
	tests := []struct {
		name string
		caps string
		want string
	}{
		{name: "rev1", caps: "IMAP4rev1", want: "APPEND INBOX {5}\r\nhello"},
		{name: "rev1_literal_plus", caps: "IMAP4rev1 LITERAL+", want: "APPEND INBOX {5+}\r\nhello"},
		{name: "rev1_rev2", caps: "IMAP4rev1 IMAP4rev2", want: "APPEND INBOX {5}\r\nhello"},
		{name: "rev2", caps: "IMAP4rev2", want: "APPEND INBOX {5+}\r\nhello"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			client, cmds := dialScripted(t, tc.caps)
			appendCmd := client.Append("INBOX", 5, nil)
			if _, err := io.WriteString(appendCmd, "hello"); err != nil {
				t.Fatalf("Write() = %v", err)
			}
			if err := appendCmd.Close(); err != nil {
				t.Fatalf("Close() = %v", err)
			}
			if _, err := appendCmd.Wait(); err != nil {
				t.Fatalf("Wait() = %v", err)
			}
			if got := <-cmds; got != tc.want {
				t.Errorf("sent %q, want %q", got, tc.want)
			}
		})
	}
}
