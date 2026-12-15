package notify

import (
	"bufio"
	"net"
	"strings"
	"testing"
)

func TestSMTPSend(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	received := make(chan string, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			received <- ""
			return
		}
		defer conn.Close()
		rw := bufio.NewReadWriter(bufio.NewReader(conn), bufio.NewWriter(conn))
		write := func(line string) {
			rw.WriteString(line + "\r\n")
			rw.Flush()
		}
		write("220 localhost ESMTP")
		var data strings.Builder
		inData := false
		for {
			line, err := rw.ReadString('\n')
			if err != nil {
				break
			}
			line = strings.TrimRight(line, "\r\n")
			if inData {
				if line == "." {
					inData = false
					write("250 ok")
					received <- data.String()
					continue
				}
				data.WriteString(line + "\n")
				continue
			}
			switch {
			case strings.HasPrefix(line, "EHLO"), strings.HasPrefix(line, "HELO"):
				write("250 localhost")
			case strings.HasPrefix(line, "MAIL FROM"):
				write("250 ok")
			case strings.HasPrefix(line, "RCPT TO"):
				write("250 ok")
			case line == "DATA":
				inData = true
				write("354 go ahead")
			case line == "QUIT":
				write("221 bye")
				return
			default:
				write("250 ok")
			}
		}
	}()

	addr := listener.Addr().(*net.TCPAddr)
	mailer := SMTP{
		Host: "127.0.0.1", Port: addr.Port,
		From: "kronach@example.org",
	}
	err = mailer.Send([]string{"pe@example.org"},
		"Kronach: überfällig: Miete", "Aufgabe: Miete\nFällig: 2026-12-10\n")
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	got := <-received
	for _, want := range []string{
		"From: kronach@example.org",
		"To: pe@example.org",
		"Subject: Kronach: überfällig: Miete",
		"Aufgabe: Miete",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("mail missing %q:\n%s", want, got)
		}
	}
}

func TestSMTPRequiresConfiguration(t *testing.T) {
	if err := (SMTP{}).Send([]string{"pe@example.org"}, "s", "b"); err == nil {
		t.Fatal("Send without host or from must fail")
	}
}
