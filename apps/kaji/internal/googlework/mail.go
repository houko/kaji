//go:build (darwin && !ios) || windows || (linux && !android)

package googlework

import (
	"context"
	"encoding/base64"
	"fmt"
	"mime"
	"net/mail"
	"net/url"
	"strings"

	"google.golang.org/api/gmail/v1"
	"google.golang.org/api/option"
)

type Draft struct {
	To, Subject, Body    string
	id, version, account string
}

func (s Service) inbox(ctx context.Context) ([]Item, error) {
	api, err := gmail.NewService(ctx, option.WithHTTPClient(s.Client))
	if err != nil {
		return nil, err
	}
	page, err := api.Users.Messages.List("me").LabelIds("INBOX").MaxResults(6).Context(ctx).Do()
	if err != nil {
		return nil, err
	}
	var result []Item
	for _, ref := range page.Messages {
		msg, err := api.Users.Messages.Get("me", ref.Id).Format("metadata").MetadataHeaders("Subject", "From").Context(ctx).Do()
		if err != nil {
			return nil, err
		}
		if msg.Payload == nil {
			continue
		}
		item := Item{URL: "https://mail.google.com/mail/?authuser=" + url.QueryEscape(s.Email) + "#inbox/" + url.PathEscape(msg.ThreadId)}
		for _, h := range msg.Payload.Headers {
			switch strings.ToLower(h.Name) {
			case "subject":
				item.Title = h.Value
			case "from":
				item.Detail = h.Value
			}
		}
		result = append(result, item)
	}
	return result, nil
}
func (d Draft) encode() (string, error) {
	addr, err := mail.ParseAddress(d.To)
	if err != nil || strings.ContainsAny(d.To+d.Subject, "\r\n\x00") || strings.TrimSpace(d.Subject) == "" || strings.TrimSpace(d.Body) == "" || len(d.Subject) > 500 || len(d.Body) > 100000 {
		return "", ErrInput
	}
	body := base64.StdEncoding.EncodeToString([]byte(d.Body))
	var b strings.Builder
	fmt.Fprintf(&b, "To: %s\r\nSubject: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: base64\r\n\r\n", addr.String(), mime.QEncoding.Encode("UTF-8", d.Subject))
	for i := 0; i < len(body); i += 76 {
		b.WriteString(body[i:min(i+76, len(body))])
		b.WriteString("\r\n")
	}
	return base64.RawURLEncoding.EncodeToString([]byte(b.String())), nil
}
func (s Service) Draft(ctx context.Context, d Draft) (Draft, error) {
	if !s.Access.Mail {
		return Draft{}, ErrConsent
	}
	raw, err := d.encode()
	if err != nil {
		return Draft{}, err
	}
	api, err := gmail.NewService(ctx, option.WithHTTPClient(s.Client))
	if err != nil {
		return Draft{}, err
	}
	saved, err := api.Users.Drafts.Create("me", &gmail.Draft{Message: &gmail.Message{Raw: raw}}).Context(ctx).Do()
	if err != nil {
		return Draft{}, err
	}
	if saved.Id == "" || saved.Message == nil || saved.Message.Id == "" {
		return Draft{}, ErrChanged
	}
	d.id, d.version, d.account = saved.Id, saved.Message.Id, s.Email
	return d, nil
}

// A Gmail draft keeps its ID across edits, but the underlying message ID changes.
func (s Service) check(ctx context.Context, d Draft) (*gmail.Service, error) {
	if !s.Access.Mail || d.account != s.Email || d.id == "" || d.version == "" {
		return nil, ErrChanged
	}
	api, err := gmail.NewService(ctx, option.WithHTTPClient(s.Client))
	if err != nil {
		return nil, err
	}
	current, err := api.Users.Drafts.Get("me", d.id).Format("minimal").Context(ctx).Do()
	if err != nil {
		return nil, err
	}
	if current.Message == nil || current.Message.Id != d.version {
		return nil, ErrChanged
	}
	return api, nil
}
func (s Service) Review(ctx context.Context, d Draft) error {
	_, err := s.check(ctx, d)
	return err
}
func (s Service) SendConfirmed(ctx context.Context, d Draft) error {
	api, err := s.check(ctx, d)
	if err != nil {
		return err
	}
	raw, err := d.encode()
	if err != nil {
		return err
	}
	// Supply exactly the reviewed content, including during a concurrent Gmail edit.
	_, err = api.Users.Drafts.Send("me", &gmail.Draft{Id: d.id, Message: &gmail.Message{Raw: raw}}).Context(ctx).Do()
	return err
}
