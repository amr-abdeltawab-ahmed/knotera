package node

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"strings"
	"time"

	"knotera/internal/safenet"
)

const maxRecipients = 50

var messageFields = []Field{
	{Name: "to", Label: "To", Type: "text", Required: true, Help: "Separate several addresses with commas."},
	{Name: "subject", Label: "Subject", Type: "text", Required: true},
	{Name: "body", Label: "Message", Type: "textarea", Required: true},
}

func email(dialer *net.Dialer) Type {
	return Type{
		Type: "email", Label: "Send Email", Kind: "action", Outputs: []string{"main"},
		Icon:        "M3 6h18v12H3zM3 7l9 6 9-6",
		Description: "Sends a plain text email",
		Fields: append([]Field{
			{Name: "credential", Label: "Email account", Type: "credential", Credentials: []string{"smtp"}, Required: true},
		}, messageFields...),
		Run: func(ctx context.Context, in Input) (Result, error) { return sendEmail(ctx, dialer, nil, in) },
	}
}

// sendEmail uses the system's certificate authorities if roots is nil.
func sendEmail(ctx context.Context, dialer *net.Dialer, roots *x509.CertPool, in Input) (Result, error) {
	account := in.Credential.Values
	from, err := mail.ParseAddress(account["from"])
	if err != nil {
		return Result{}, Permanent(fmt.Errorf("sender: %w", err))
	}
	to, err := parseRecipients(in.Config)
	if err != nil {
		return Result{}, err
	}
	sum := sha256.Sum256([]byte(in.Key))
	messageID := "<" + hex.EncodeToString(sum[:16]) + "@knotera>" // the same for every attempt
	message := compose(from, to, Text(in.Config["subject"]), Text(in.Config["body"]), messageID)

	conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(account["host"], account["port"]))
	if errors.Is(err, safenet.ErrBlocked) {
		return Result{}, Permanent(err)
	} else if err != nil {
		return Result{}, err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() }) // net/smtp does not support contexts
	defer stop()

	if err := deliver(conn, account, roots, from, to, message); err != nil {
		if reply, ok := errors.AsType[*textproto.Error](err); ok && reply.Code >= 500 {
			err = Permanent(err)
		}
		return Result{}, err
	}
	return Result{Output: map[string]any{"to": addresses(to), "message_id": messageID}}, nil
}

func parseRecipients(config map[string]any) ([]*mail.Address, error) {
	to, err := mail.ParseAddressList(Text(config["to"]))
	if err != nil {
		return nil, Permanent(fmt.Errorf("recipients: %w", err))
	}
	if len(to) > maxRecipients {
		return nil, Permanent(fmt.Errorf("more than %d recipients", maxRecipients))
	}
	return to, nil
}

func addresses(list []*mail.Address) []any {
	out := make([]any, len(list))
	for i, address := range list {
		out[i] = address.Address
	}
	return out
}

func deliver(conn net.Conn, account map[string]string, roots *x509.CertPool, from *mail.Address, to []*mail.Address, message []byte) error {
	host := account["host"]
	tlsConfig := &tls.Config{ServerName: host, RootCAs: roots}
	if account["security"] == "TLS" {
		conn = tls.Client(conn, tlsConfig)
	}
	client, err := smtp.NewClient(conn, host)
	if err != nil {
		return err
	}
	if account["security"] == "STARTTLS" {
		if err := client.StartTLS(tlsConfig); err != nil {
			return fmt.Errorf("start encryption: %w", err)
		}
	}
	if account["username"] != "" {
		if err := client.Auth(smtp.PlainAuth("", account["username"], account["password"], host)); err != nil {
			return fmt.Errorf("sign in to mail server: %w", err)
		}
	}
	if err := client.Mail(from.Address); err != nil {
		return err
	}
	for _, address := range to {
		if err := client.Rcpt(address.Address); err != nil {
			return fmt.Errorf("%s: %w", address.Address, err)
		}
	}
	body, err := client.Data()
	if err != nil {
		return err
	}
	if _, err := body.Write(message); err != nil {
		return err
	}
	if err := body.Close(); err != nil {
		return err
	}
	client.Quit() // the server has accepted the message, so an error here does not matter
	return nil
}

// compose leaves out the sender if from is nil, and the ID if messageID is empty.
func compose(from *mail.Address, to []*mail.Address, subject, body, messageID string) []byte {
	recipients := make([]string, len(to))
	for i, address := range to {
		recipients[i] = address.String()
	}
	subject = strings.Join(strings.Fields(subject), " ") // a line break would start a new header
	sender := ""
	if from != nil {
		sender = from.String()
	}
	var out bytes.Buffer
	for _, header := range [][2]string{
		{"From", sender},
		{"To", strings.Join(recipients, ",\r\n ")},
		{"Subject", mime.QEncoding.Encode("utf-8", subject)},
		{"Date", time.Now().Format(time.RFC1123Z)},
		{"Message-ID", messageID},
		{"MIME-Version", "1.0"},
		{"Content-Type", "text/plain; charset=utf-8"},
		{"Content-Transfer-Encoding", "quoted-printable"},
	} {
		if header[1] != "" {
			fmt.Fprintf(&out, "%s: %s\r\n", header[0], header[1])
		}
	}
	out.WriteString("\r\n")
	writer := quotedprintable.NewWriter(&out)
	writer.Write([]byte(body)) // writing to a buffer cannot fail
	writer.Close()
	return out.Bytes()
}
