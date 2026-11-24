package email

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"net/textproto"
	"strings"
	"time"
)

// Attachment is one MIME attachment.
type Attachment struct {
	Filename    string
	ContentType string
	Data        []byte
}

// Message is the logical email to build.
type Message struct {
	From, ReplyTo string
	To, Cc, Bcc   []string
	Subject       string
	Text, HTML    string
	Attachments   []Attachment
	MessageID     string
	Headers       map[string]string
	Workspace     string
	App           string
}

func formatHeaderAddress(raw string) (string, error) {
	raw = stripCRLF(raw)
	if raw == "" {
		return "", nil
	}
	addr, err := mail.ParseAddress(raw)
	if err != nil {
		return "", err
	}
	return addr.String(), nil
}

// Build produces RFC 5322 bytes for SMTP DATA.
func Build(msg Message) ([]byte, error) {
	if msg.MessageID == "" {
		id := make([]byte, 16)
		rand.Read(id)
		msg.MessageID = fmt.Sprintf("<%s@meadow.local>", hex.EncodeToString(id))
	}
	from, err := formatHeaderAddress(msg.From)
	if err != nil {
		return nil, err
	}
	subject := mime.QEncoding.Encode("utf-8", stripCRLF(msg.Subject))
	var head bytes.Buffer
	head.WriteString(fmt.Sprintf("From: %s\r\n", from))
	head.WriteString(fmt.Sprintf("Date: %s\r\n", time.Now().UTC().Format(time.RFC1123Z)))
	head.WriteString(fmt.Sprintf("Message-ID: %s\r\n", msg.MessageID))
	head.WriteString(fmt.Sprintf("Subject: %s\r\n", subject))
	head.WriteString("MIME-Version: 1.0\r\n")
	head.WriteString("Auto-Submitted: auto-generated\r\n")
	if len(msg.To) > 0 {
		head.WriteString("To: " + strings.Join(msg.To, ", ") + "\r\n")
	}
	if len(msg.Cc) > 0 {
		head.WriteString("Cc: " + strings.Join(msg.Cc, ", ") + "\r\n")
	}
	if msg.ReplyTo != "" {
		reply, err := formatHeaderAddress(msg.ReplyTo)
		if err != nil {
			return nil, err
		}
		head.WriteString("Reply-To: " + reply + "\r\n")
	}
	if msg.Workspace != "" {
		head.WriteString("X-Flutics-Workspace: " + stripCRLF(msg.Workspace) + "\r\n")
		head.WriteString("X-Meadow-Workspace: " + stripCRLF(msg.Workspace) + "\r\n")
	}
	if msg.App != "" {
		head.WriteString("X-Flutics-App: " + stripCRLF(msg.App) + "\r\n")
		head.WriteString("X-Meadow-App: " + stripCRLF(msg.App) + "\r\n")
	}
	for k, v := range msg.Headers {
		head.WriteString(fmt.Sprintf("%s: %s\r\n", k, stripCRLF(v)))
	}

	var body bytes.Buffer
	if len(msg.Attachments) == 0 && (msg.Text != "" && msg.HTML == "" || msg.HTML != "" && msg.Text == "") {
		ct := "text/plain; charset=utf-8"
		payload := msg.Text
		if msg.HTML != "" {
			ct = "text/html; charset=utf-8"
			payload = msg.HTML
		}
		head.WriteString("Content-Type: " + ct + "\r\n")
		head.WriteString("Content-Transfer-Encoding: quoted-printable\r\n\r\n")
		var qp bytes.Buffer
		w := quotedprintable.NewWriter(&qp)
		w.Write([]byte(payload))
		w.Close()
		head.Write(qp.Bytes())
		return head.Bytes(), nil
	}

	mix := multipart.NewWriter(&body)
	head.WriteString(fmt.Sprintf("Content-Type: multipart/mixed; boundary=%q\r\n\r\n", mix.Boundary()))
	alt := multipart.NewWriter(&body)
	altBoundary := alt.Boundary()
	mixPart, _ := mix.CreatePart(textproto.MIMEHeader{
		"Content-Type": {fmt.Sprintf(`multipart/alternative; boundary="%s"`, altBoundary)},
	})
	altW := multipart.NewWriter(mixPart)
	altW.SetBoundary(altBoundary)
	if msg.Text != "" {
		p, _ := altW.CreatePart(textproto.MIMEHeader{
			"Content-Type":              {"text/plain; charset=utf-8"},
			"Content-Transfer-Encoding": {"quoted-printable"},
		})
		w := quotedprintable.NewWriter(p)
		w.Write([]byte(msg.Text))
		w.Close()
	}
	if msg.HTML != "" {
		p, _ := altW.CreatePart(textproto.MIMEHeader{
			"Content-Type":              {"text/html; charset=utf-8"},
			"Content-Transfer-Encoding": {"quoted-printable"},
		})
		w := quotedprintable.NewWriter(p)
		w.Write([]byte(msg.HTML))
		w.Close()
	}
	altW.Close()
	for _, att := range msg.Attachments {
		ct := att.ContentType
		if ct == "" {
			ct = "application/octet-stream"
		}
		fn := stripCRLF(att.Filename)
		if fn == "" {
			fn = "attachment"
		}
		disp := mime.FormatMediaType("attachment", map[string]string{"filename": fn})
		typeHdr := mime.FormatMediaType(ct, map[string]string{"name": fn})
		p, _ := mix.CreatePart(textproto.MIMEHeader{
			"Content-Type":              {typeHdr},
			"Content-Transfer-Encoding": {"base64"},
			"Content-Disposition":       {disp},
		})
		enc := base64.StdEncoding.EncodeToString(att.Data)
		p.Write([]byte(enc))
	}
	mix.Close()
	return append(head.Bytes(), body.Bytes()...), nil
}

func stripCRLF(s string) string {
	s = strings.ReplaceAll(s, "\r", "")
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) > 998 {
		s = s[:998]
	}
	return s
}
