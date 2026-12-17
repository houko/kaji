//go:build (darwin && !ios) || windows || (linux && !android)

package googlework

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"google.golang.org/api/calendar/v3"
	"google.golang.org/api/docs/v1"
	"google.golang.org/api/drive/v3"
	"google.golang.org/api/option"
	"google.golang.org/api/sheets/v4"
	"google.golang.org/api/slides/v1"
)

type Product string

const (
	Drive    Product = "Drive"
	Docs     Product = "Docs"
	Sheets   Product = "Sheets"
	Slides   Product = "Slides"
	Gmail    Product = "Gmail"
	Calendar Product = "Calendar"
	Meet     Product = "Meet"
)

type Item struct{ Title, Detail, URL string }
type Service struct {
	Client *http.Client
	Access Access
	Email  string
}

func (a Access) Allows(p Product) bool {
	switch p {
	case Gmail:
		return a.Mail
	case Calendar, Meet:
		return a.Events
	case Drive, Docs, Sheets, Slides:
		return a.Files
	}
	return false
}

var ErrInput = errors.New("invalid fields")
var ErrChanged = errors.New("draft changed")

func SafeLink(raw string) bool {
	u, e := url.Parse(raw)
	if e != nil || u.Scheme != "https" || u.User != nil {
		return false
	}
	switch u.Host {
	case "drive.google.com", "docs.google.com", "mail.google.com", "calendar.google.com", "www.google.com", "meet.google.com", "slides.google.com", "sheets.google.com":
		return true
	}
	return false
}

func (s Service) Recent(ctx context.Context, p Product) ([]Item, error) {
	if !s.Access.Allows(p) {
		return nil, ErrConsent
	}
	opt := option.WithHTTPClient(s.Client)
	var list []Item
	switch p {
	case Calendar, Meet:
		api, err := calendar.NewService(ctx, opt)
		if err != nil {
			return nil, err
		}
		events, err := api.Events.List("primary").TimeMin(time.Now().Format(time.RFC3339)).SingleEvents(true).OrderBy("startTime").MaxResults(50).Context(ctx).Do()
		if err != nil {
			return nil, err
		}
		for _, event := range events.Items {
			link := event.HtmlLink
			if p == Meet {
				link = event.HangoutLink
				if link == "" {
					continue
				}
			}
			when := ""
			if event.Start != nil {
				when = event.Start.Date
				if tm, e := time.Parse(time.RFC3339, event.Start.DateTime); e == nil {
					when = tm.Local().Format("01-02 15:04 MST")
				}
			}
			list = append(list, Item{event.Summary, when, link})
			if len(list) >= 12 {
				break
			}
		}
	case Gmail:
		return s.inbox(ctx)
	default:
		api, err := drive.NewService(ctx, opt)
		if err != nil {
			return nil, err
		}
		query := "trashed = false"
		if typ := map[Product]string{Docs: "document", Sheets: "spreadsheet", Slides: "presentation"}[p]; typ != "" {
			query += " and mimeType = 'application/vnd.google-apps." + typ + "'"
		}
		files, err := api.Files.List().Q(query).Fields("files(name,webViewLink,modifiedTime)").PageSize(12).OrderBy("modifiedTime desc").Context(ctx).Do()
		if err != nil {
			return nil, err
		}
		for _, f := range files.Files {
			tm, _ := time.Parse(time.RFC3339, f.ModifiedTime)
			list = append(list, Item{f.Name, tm.Local().Format("01-02 15:04"), f.WebViewLink})
		}
	}
	return list, nil
}

// Creation is a single write. Open the resulting file in its native editor.
func (s Service) Create(ctx context.Context, p Product, title string, start time.Time, duration time.Duration) (Item, error) {
	if !s.Access.Allows(p) {
		return Item{}, ErrConsent
	}
	title = strings.TrimSpace(title)
	if title == "" {
		return Item{}, ErrInput
	}
	opt := option.WithHTTPClient(s.Client)
	out := Item{Title: title}
	switch p {
	case Drive:
		api, err := drive.NewService(ctx, opt)
		if err != nil {
			return out, err
		}
		f, err := api.Files.Create(&drive.File{Name: title, MimeType: "application/vnd.google-apps.folder"}).Fields("webViewLink").Context(ctx).Do()
		if err != nil {
			return out, err
		}
		out.URL = f.WebViewLink
	case Docs:
		api, err := docs.NewService(ctx, opt)
		if err != nil {
			return out, err
		}
		f, err := api.Documents.Create(&docs.Document{Title: title}).Context(ctx).Do()
		if err != nil {
			return out, err
		}
		out.URL = "https://docs.google.com/document/d/" + url.PathEscape(f.DocumentId) + "/edit"
	case Sheets:
		api, err := sheets.NewService(ctx, opt)
		if err != nil {
			return out, err
		}
		f, err := api.Spreadsheets.Create(&sheets.Spreadsheet{Properties: &sheets.SpreadsheetProperties{Title: title}}).Context(ctx).Do()
		if err != nil {
			return out, err
		}
		out.URL = f.SpreadsheetUrl
	case Slides:
		api, err := slides.NewService(ctx, opt)
		if err != nil {
			return out, err
		}
		f, err := api.Presentations.Create(&slides.Presentation{Title: title}).Context(ctx).Do()
		if err != nil {
			return out, err
		}
		out.URL = "https://docs.google.com/presentation/d/" + url.PathEscape(f.PresentationId) + "/edit"
	case Meet, Calendar:
		if !start.After(time.Now()) || duration < time.Minute || duration > 24*time.Hour {
			return out, ErrInput
		}
		api, err := calendar.NewService(ctx, opt)
		if err != nil {
			return out, err
		}
		event := &calendar.Event{Summary: title, Start: &calendar.EventDateTime{DateTime: start.Format(time.RFC3339)}, End: &calendar.EventDateTime{DateTime: start.Add(duration).Format(time.RFC3339)}}
		if p == Meet {
			event.ConferenceData = &calendar.ConferenceData{CreateRequest: &calendar.CreateConferenceRequest{RequestId: rand.Text(), ConferenceSolutionKey: &calendar.ConferenceSolutionKey{Type: "hangoutsMeet"}}}
		}
		saved, err := api.Events.Insert("primary", event).ConferenceDataVersion(1).SendUpdates("none").Context(ctx).Do()
		if err != nil {
			return out, err
		}
		out.URL = saved.HtmlLink
		if p == Meet && saved.HangoutLink != "" {
			out.URL = saved.HangoutLink
		}
		out.Detail = start.Format("01-02 15:04 MST")
	default:
		return out, ErrInput
	}
	return out, nil
}
