//go:build !js

package googlework

import (
	"context"
	"encoding/base64"
	"mime"
	"net/mail"
	"net/url"
	"strings"
	"sync"
	"unsafe"

	"google.golang.org/api/gmail/v1"
	"google.golang.org/api/option"
)

var draftMimeBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, 0, 8192)
		return &b
	},
}

type Draft struct {
	To, Subject, Body    string
	ID, Version, Account string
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
	n := len(page.Messages)
	if n == 0 {
		return nil, nil
	}
	urlPrefix := "https://mail.google.com/mail/?authuser=" + url.QueryEscape(s.Email) + "#inbox/"
	parseMsg := func(msg *gmail.Message) (Item, bool) {
		if msg.Payload == nil {
			return Item{}, false
		}
		item := Item{URL: urlPrefix + url.PathEscape(msg.ThreadId)}
		for _, h := range msg.Payload.Headers {
			switch {
			case strings.EqualFold(h.Name, "subject"):
				item.Title = h.Value
			case strings.EqualFold(h.Name, "from"):
				item.Detail = h.Value
			}
		}
		return item, true
	}
	if n == 1 {
		msg, err := api.Users.Messages.Get("me", page.Messages[0].Id).Format("metadata").MetadataHeaders("Subject", "From").Context(ctx).Do()
		if err != nil {
			return nil, err
		}
		if item, ok := parseMsg(msg); ok {
			return []Item{item}, nil
		}
		return nil, nil
	}

	type slot struct {
		item Item
		ok   bool
	}
	slots := make([]slot, n)
	fetchCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	var (
		wg       sync.WaitGroup
		errOnce  sync.Once
		firstErr error
	)
	wg.Add(n)
	for i, ref := range page.Messages {
		go func(idx int, id string) {
			defer wg.Done()
			msg, err := api.Users.Messages.Get("me", id).Format("metadata").MetadataHeaders("Subject", "From").Context(fetchCtx).Do()
			if err != nil {
				errOnce.Do(func() {
					firstErr = err
					cancel()
				})
				return
			}
			if item, ok := parseMsg(msg); ok {
				slots[idx] = slot{item: item, ok: true}
			}
		}(i, ref.Id)
	}
	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}
	result := make([]Item, 0, n)
	for _, sl := range slots {
		if sl.ok {
			result = append(result, sl.item)
		}
	}
	return result, nil
}
func (d Draft) encode() (string, error) {
	addr, err := mail.ParseAddress(d.To)
	if err != nil || strings.ContainsAny(d.To, "\r\n\x00") || strings.ContainsAny(d.Subject, "\r\n\x00") || strings.TrimSpace(d.Subject) == "" || strings.TrimSpace(d.Body) == "" || len(d.Subject) > 500 || len(d.Body) > 100000 {
		return "", ErrInput
	}
	addrStr := addr.String()
	subjStr := mime.QEncoding.Encode("UTF-8", d.Subject)
	const (
		prefixTo   = "To: "
		prefixSubj = "\r\nSubject: "
		mimeTail   = "\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: base64\r\n\r\n"
	)
	encLen := base64.StdEncoding.EncodedLen(len(d.Body))
	lines := (encLen + 75) / 76
	need := len(prefixTo) + len(addrStr) + len(prefixSubj) + len(subjStr) + len(mimeTail) + encLen + lines*2
	bufPtr := draftMimeBufPool.Get().(*[]byte)
	mimeBuf := *bufPtr
	if cap(mimeBuf) < need {
		mimeBuf = make([]byte, 0, need)
	} else {
		mimeBuf = mimeBuf[:0]
	}
	mimeBuf = append(mimeBuf, prefixTo...)
	mimeBuf = append(mimeBuf, addrStr...)
	mimeBuf = append(mimeBuf, prefixSubj...)
	mimeBuf = append(mimeBuf, subjStr...)
	mimeBuf = append(mimeBuf, mimeTail...)

	// 57 raw bytes encode to exactly 76 base64 characters with no intermediate padding.
	bodyBytes := unsafe.Slice(unsafe.StringData(d.Body), len(d.Body))
	for i := 0; i < len(bodyBytes); i += 57 {
		end := min(i+57, len(bodyBytes))
		chunkLen := base64.StdEncoding.EncodedLen(end - i)
		off := len(mimeBuf)
		mimeBuf = mimeBuf[:off+chunkLen+2]
		base64.StdEncoding.Encode(mimeBuf[off:off+chunkLen], bodyBytes[i:end])
		mimeBuf[off+chunkLen] = '\r'
		mimeBuf[off+chunkLen+1] = '\n'
	}
	out := make([]byte, base64.RawURLEncoding.EncodedLen(len(mimeBuf)))
	base64.RawURLEncoding.Encode(out, mimeBuf)
	if cap(mimeBuf) <= 256*1024 {
		*bufPtr = mimeBuf[:0]
		draftMimeBufPool.Put(bufPtr)
	}
	return unsafe.String(unsafe.SliceData(out), len(out)), nil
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
	d.ID, d.Version, d.Account = saved.Id, saved.Message.Id, s.Email
	return d, nil
}

// A Gmail draft keeps its ID across edits, but the underlying message ID changes.
func (s Service) check(ctx context.Context, d Draft) (*gmail.Service, error) {
	if !s.Access.Mail || d.Account != s.Email || d.ID == "" || d.Version == "" {
		return nil, ErrChanged
	}
	api, err := gmail.NewService(ctx, option.WithHTTPClient(s.Client))
	if err != nil {
		return nil, err
	}
	current, err := api.Users.Drafts.Get("me", d.ID).Format("minimal").Context(ctx).Do()
	if err != nil {
		return nil, err
	}
	if current.Message == nil || current.Message.Id != d.Version {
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
	_, err = api.Users.Drafts.Send("me", &gmail.Draft{Id: d.ID, Message: &gmail.Message{Raw: raw}}).Context(ctx).Do()
	return err
}
