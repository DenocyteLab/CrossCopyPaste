package mail

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"strings"
	"time"
)

//go:embed logo.png
var logoPNG []byte

// SMTP sends email through an SMTP server, over TLS (STARTTLS): Amazon SES's
// is email-smtp.<region>.amazonaws.com:587, with the SMTP credentials made
// in the SES console.
type SMTP struct {
	Addr     string // host:port
	Username string
	Password string
	From     string // like "Cross Copy Paste <no-reply@crosscopypaste.com>"
	Site     string // like "https://crosscopypaste.com", for links
}

func (s *SMTP) Send(ctx context.Context, m Message) error {
	from, err := mail.ParseAddress(s.From)
	if err != nil {
		return fmt.Errorf("the From address: %w", err)
	}
	msg, err := Build(m, s.From, s.Site, time.Now())
	if err != nil {
		return err
	}
	host, _, err := net.SplitHostPort(s.Addr)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", s.Addr)
	if err != nil {
		return err
	}
	defer conn.Close()
	if deadline, ok := ctx.Deadline(); ok {
		conn.SetDeadline(deadline)
	}
	c, err := smtp.NewClient(conn, host)
	if err != nil {
		return err
	}
	defer c.Close()
	if err := c.Hello(domainOf(from.Address)); err != nil {
		return err
	}
	if ok, _ := c.Extension("STARTTLS"); ok {
		if err := c.StartTLS(&tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}); err != nil {
			return err
		}
	} else if !isLoopback(host) {
		return errors.New("the mail server doesn't offer TLS, so the email wasn't sent")
	}
	if s.Username != "" {
		if err := c.Auth(smtp.PlainAuth("", s.Username, s.Password, host)); err != nil {
			return err
		}
	}
	if err := c.Mail(from.Address); err != nil {
		return err
	}
	if err := c.Rcpt(m.To); err != nil {
		return err
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(msg); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return c.Quit()
}

func isLoopback(host string) bool {
	ip := net.ParseIP(host)
	return host == "localhost" || ip != nil && ip.IsLoopback()
}

func domainOf(address string) string {
	if _, d, ok := strings.Cut(address, "@"); ok {
		return d
	}
	return "localhost"
}

// Build makes the whole email: headers, then a plain-text part and an HTML
// part with the logo attached to it.
func Build(m Message, from, site string, date time.Time) ([]byte, error) {
	to, err := mail.ParseAddress(m.To)
	if err != nil || to.Name != "" || strings.ContainsAny(m.To, "\r\n<>") {
		return nil, fmt.Errorf("%q isn't an email address", m.To)
	}
	sender, err := mail.ParseAddress(from)
	if err != nil {
		return nil, fmt.Errorf("the From address: %w", err)
	}
	var body bytes.Buffer
	alt := multipart.NewWriter(&body)

	text, err := alt.CreatePart(textproto.MIMEHeader{
		"Content-Type":              {"text/plain; charset=utf-8"},
		"Content-Transfer-Encoding": {"quoted-printable"},
	})
	if err != nil {
		return nil, err
	}
	if err := writeQP(text, Text(m, site)); err != nil {
		return nil, err
	}

	var related bytes.Buffer
	rel := multipart.NewWriter(&related)
	htmlPart, err := rel.CreatePart(textproto.MIMEHeader{
		"Content-Type":              {"text/html; charset=utf-8"},
		"Content-Transfer-Encoding": {"quoted-printable"},
	})
	if err != nil {
		return nil, err
	}
	if err := writeQP(htmlPart, HTML(m, site)); err != nil {
		return nil, err
	}
	logo, err := rel.CreatePart(textproto.MIMEHeader{
		"Content-Type":              {"image/png"},
		"Content-Transfer-Encoding": {"base64"},
		"Content-Id":                {"<logo>"},
		"Content-Disposition":       {`inline; filename="logo.png"`},
	})
	if err != nil {
		return nil, err
	}
	enc := base64.StdEncoding.EncodeToString(logoPNG)
	for len(enc) > 76 {
		fmt.Fprintf(logo, "%s\r\n", enc[:76])
		enc = enc[76:]
	}
	fmt.Fprintf(logo, "%s\r\n", enc)
	if err := rel.Close(); err != nil {
		return nil, err
	}
	relPart, err := alt.CreatePart(textproto.MIMEHeader{"Content-Type": {"multipart/related; boundary=" + rel.Boundary()}})
	if err != nil {
		return nil, err
	}
	relPart.Write(related.Bytes())
	if err := alt.Close(); err != nil {
		return nil, err
	}

	var out bytes.Buffer
	id := make([]byte, 16)
	rand.Read(id)
	for _, h := range [][2]string{
		{"From", sender.String()},
		{"To", to.Address},
		{"Subject", mime.QEncoding.Encode("utf-8", Subject(m))},
		{"Date", date.Format(time.RFC1123Z)},
		{"Message-ID", "<" + hex.EncodeToString(id) + "@" + domainOf(sender.Address) + ">"},
		{"MIME-Version", "1.0"},
		{"Auto-Submitted", "auto-generated"},
		{"Content-Type", "multipart/alternative; boundary=" + alt.Boundary()},
	} {
		fmt.Fprintf(&out, "%s: %s\r\n", h[0], h[1])
	}
	out.WriteString("\r\n")
	out.Write(body.Bytes())
	return out.Bytes(), nil
}

func writeQP(w interface{ Write([]byte) (int, error) }, s string) error {
	qp := quotedprintable.NewWriter(w)
	if _, err := qp.Write([]byte(strings.ReplaceAll(s, "\n", "\r\n"))); err != nil {
		return err
	}
	return qp.Close()
}
