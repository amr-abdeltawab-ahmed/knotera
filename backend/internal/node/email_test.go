package node

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"fmt"
	"io"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/http/httptest"
	"net/mail"
	"net/netip"
	"net/textproto"
	"strings"
	"testing"
	"time"

	"knotera/internal/safenet"
)

// mailServer accepts one message at a time and returns its address and the
// accepted messages. It requires a password unless security is "None".
func mailServer(t *testing.T, security string) (port string, roots *x509.CertPool, messages chan string) {
	web := httptest.NewUnstartedServer(nil) // only for its certificate, which is valid for 127.0.0.1
	web.StartTLS()
	t.Cleanup(web.Close)
	config := &tls.Config{Certificates: web.TLS.Certificates}
	roots = x509.NewCertPool()
	roots.AddCert(web.Certificate())

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	messages = make(chan string, 10)
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go serveMail(conn, config, security, messages)
		}
	}()
	_, port, _ = net.SplitHostPort(listener.Addr().String())
	return port, roots, messages
}

func serveMail(conn net.Conn, config *tls.Config, security string, messages chan string) {
	defer func() { conn.Close() }()
	encrypted := security == "TLS"
	if encrypted {
		conn = tls.Server(conn, config)
	}
	in := bufio.NewReader(conn)
	reply := func(line string) { fmt.Fprint(conn, line+"\r\n") }
	signedIn := security == "None"
	reply("220 ready")
	for {
		line, err := in.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimSpace(line)
		switch command, argument, _ := strings.Cut(line, " "); command {
		case "EHLO":
			if encrypted {
				reply("250-hello\r\n250 AUTH PLAIN")
			} else {
				reply("250-hello\r\n250 STARTTLS")
			}
		case "STARTTLS":
			reply("220 go ahead")
			conn = tls.Server(conn, config)
			in = bufio.NewReader(conn)
			encrypted = true
		case "AUTH":
			if argument == "PLAIN "+base64.StdEncoding.EncodeToString([]byte("\x00ada\x00mail-password")) && encrypted {
				signedIn = true
				reply("235 welcome")
			} else {
				reply("535 wrong password")
			}
		case "MAIL":
			if signedIn {
				reply("250 ok")
			} else {
				reply("530 sign in first")
			}
		case "RCPT":
			switch {
			case strings.Contains(line, "unknown@"):
				reply("550 no such user")
			case strings.Contains(line, "busy@"):
				reply("450 try later")
			default:
				reply("250 ok")
			}
		case "DATA":
			reply("354 send it")
			data, _ := io.ReadAll(textproto.NewReader(in).DotReader())
			messages <- string(data)
			reply("250 accepted")
		case "QUIT":
			reply("221 bye")
			return
		default:
			reply("250 ok")
		}
	}
}

func testEmail(port, security string, change func(in *Input)) Input {
	in := Input{
		Key: "execution:email_1",
		Config: map[string]any{
			"to": `"Bob, Builder" <bob@example.com>, eve@example.com`, "subject": "Größe\r\nBcc: spy@example.com", "body": "Hé\n.\nend = 1",
		},
		Credential: &Credential{Type: "smtp", Values: map[string]string{
			"host": "127.0.0.1", "port": port, "security": security, "username": "ada", "password": "mail-password", "from": "Knotera <alerts@example.com>",
		}},
	}
	if security == "None" {
		in.Credential.Values["username"] = ""
	}
	if change != nil {
		change(&in)
	}
	return in
}

func TestEmail(t *testing.T) {
	dialer := safenet.NewDialer([]netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")})
	for _, security := range []string{"STARTTLS", "TLS", "None"} {
		t.Run(security, func(t *testing.T) {
			port, roots, messages := mailServer(t, security)
			result, err := sendEmail(t.Context(), dialer, roots, testEmail(port, security, nil))
			if err != nil {
				t.Fatal(err)
			}
			message, err := mail.ReadMessage(strings.NewReader(<-messages))
			if err != nil {
				t.Fatal(err)
			}
			subject, _ := new(mime.WordDecoder).DecodeHeader(message.Header.Get("Subject"))
			body, _ := io.ReadAll(quotedprintable.NewReader(message.Body))
			if subject != "Größe Bcc: spy@example.com" || message.Header.Get("Bcc") != "" {
				t.Errorf("unexpected headers: %v", message.Header)
			}
			if got := strings.ReplaceAll(string(body), "\r\n", "\n"); strings.TrimSuffix(got, "\n") != "Hé\n.\nend = 1" {
				t.Errorf("unexpected body: %q", got)
			}
			if to, err := message.Header.AddressList("To"); err != nil || len(to) != 2 || to[0].Name != "Bob, Builder" {
				t.Errorf("unexpected recipients: %v, %v", to, err)
			}
			if output := result.Output.(map[string]any); output["message_id"] != message.Header.Get("Message-ID") {
				t.Errorf("unexpected output: %v", output)
			}
		})
	}
}

func TestEmailErrors(t *testing.T) {
	dialer := safenet.NewDialer([]netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")})
	port, roots, messages := mailServer(t, "STARTTLS")
	for name, test := range map[string]struct {
		change    func(in *Input)
		roots     *x509.CertPool
		permanent bool
	}{
		"wrong password":        {func(in *Input) { in.Credential.Values["password"] = "nope" }, roots, true},
		"unknown recipient":     {func(in *Input) { in.Config["to"] = "unknown@example.com" }, roots, true},
		"server is busy":        {func(in *Input) { in.Config["to"] = "busy@example.com" }, roots, false},
		"not an address":        {func(in *Input) { in.Config["to"] = "bob" }, roots, true},
		"no recipients":         {func(in *Input) { in.Config["to"] = nil }, roots, true},
		"untrusted certificate": {nil, x509.NewCertPool(), false},
	} {
		_, err := sendEmail(t.Context(), dialer, test.roots, testEmail(port, "STARTTLS", test.change))
		if err == nil || IsPermanent(err) != test.permanent {
			t.Errorf("%s: got %v, permanent %v", name, err, IsPermanent(err))
		}
	}
	if _, err := sendEmail(t.Context(), safenet.NewDialer(nil), roots, testEmail(port, "STARTTLS", nil)); !IsPermanent(err) {
		t.Errorf("a private mail server must be blocked, got %v", err)
	}
	if len(messages) != 0 {
		t.Error("a failed email was delivered")
	}

	silent, err := net.Listen("tcp", "127.0.0.1:0") // accepts connections but never answers
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	_, port, _ = net.SplitHostPort(silent.Addr().String())
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	started := time.Now()
	if _, err := sendEmail(ctx, dialer, roots, testEmail(port, "TLS", nil)); err == nil || time.Since(started) > 5*time.Second {
		t.Errorf("the time limit was ignored: %v after %s", err, time.Since(started))
	}
}
