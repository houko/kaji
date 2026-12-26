package state

import (
	"reflect"
	"strconv"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/widget"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

const (
	// LiveWidgetKind is the kind of nsgo.yaml's Home Screen widget.
	LiveWidgetKind = "sessions"
	// liveWidgetRefresh is how old the time a widget shows may grow while the app runs.
	liveWidgetRefresh = 5 * time.Minute
	// liveWidgetRows is how many sessions a medium widget lists.
	liveWidgetRows = 3
)

// publishWidget shows v in the widgets: titles and states, never what a session was asked to run. A second entry replaces it once it is no longer current, as nothing else tells the widget that the app stopped running.
func (l *LiveState) publishWidget(v liveView) {
	if !widget.Available() {
		return
	}
	if v.none {
		if len(l.widgetShown) > 0 || l.hasWidgetKey || l.widgetAt.IsZero() {
			_ = widget.Update(LiveWidgetKind)
			l.widgetShown, l.hasWidgetKey, l.widgetAt = nil, false, v.now
		}
		return
	}
	if !v.ready {
		return
	}
	var list []liveSession
	for _, a := range v.sessions {
		if a.active() {
			list = append(list, a)
		}
	}
	if len(list) == 0 && v.unsure {
		// Sessions ran on a computer that is gone: that none runs is not known, so the last timeline goes stale instead.
		return
	}
	confirmed := v.confirmed
	for _, a := range list {
		if a.Confirmed.Before(confirmed) {
			confirmed = a.Confirmed
		}
	}
	key := makeLiveWidgetKey(v, list)
	if l.hasWidgetKey && key == l.widgetKey && confirmed.Sub(l.widgetAt) < liveWidgetRefresh && (v.visible || !confirmed.After(l.widgetAt)) {
		return
	}
	// What it shows apart from the time tells whether anything changed.
	bare := []widget.Entry{l.widgetEntry(v, list, "", false)}
	if reflect.DeepEqual(bare, l.widgetShown) && confirmed.Sub(l.widgetAt) < liveWidgetRefresh && (v.visible || !confirmed.After(l.widgetAt)) {
		l.widgetKey, l.hasWidgetKey = key, true
		return
	}
	asOf := liveClock(v.words, confirmed)
	stale := l.widgetEntry(v, list, asOf, true)
	stale.Date = confirmed.Add(liveStale)
	if widget.Update(LiveWidgetKind, l.widgetEntry(v, list, asOf, false), stale) == nil {
		l.widgetShown, l.widgetKey, l.hasWidgetKey, l.widgetAt = bare, key, true, confirmed
	}
}

func makeLiveWidgetKey(v liveView, list []liveSession) liveWidgetKey {
	key := liveWidgetKey{lang: v.lang, count: len(list)}
	for i := 0; i < len(list) && i < liveWidgetRows; i++ {
		a := list[i]
		since := a.timer(v.now)
		key.rows[i] = liveWidgetRowKey{
			serverID:      a.ServerID,
			id:            a.ID,
			title:         a.Title,
			kind:          a.Kind,
			timerUnixNano: since.UnixNano(),
			hasTimer:      !since.IsZero(),
		}
	}
	return key
}

// widgetEntry is the widget at one time; a stale one keeps the titles and says when they were true, without colors or running clocks.
func (l *LiveState) widgetEntry(v liveView, list []liveSession, asOf string, stale bool) widget.Entry {
	small, medium := l.widgetSmall(v, list, asOf, stale), l.widgetMedium(v, list, asOf, stale)
	e := widget.Entry{View: small, Families: map[widget.Family]widget.View{widget.Small: small, widget.Medium: medium}, URL: composeLink}
	if len(list) > 0 {
		e.URL = BuildSessionDeepLink(list[0].ServerID, list[0].ID)
	}
	return e
}

func liveCaption(text string, color widget.Color) widget.View {
	return widget.Text{Content: text, Style: widget.Style{TextStyle: widget.Caption, Color: color, MaxLines: 1}}
}

// liveCaptionFill takes the width its row has left. A Spacer beside a caption would take a share of the width first and cut the caption short.
func liveCaptionFill(text string, align widget.Align) widget.View {
	return widget.Text{Content: text, Style: widget.Style{TextStyle: widget.Caption, Color: widget.Secondary, MaxLines: 1, FillWidth: true, AlignItems: align}}
}

// liveDot is a state's dot, drawn alike by both systems.
func liveDot(k AttentionKind, stale bool) widget.View {
	color := liveColor(k)
	if stale {
		color = widget.Secondary
	}
	return widget.Symbol{Name: "circle.fill", Style: widget.Style{FontSize: 9, Color: color}}
}

func liveTimer(since time.Time, width core.Points) widget.View {
	return widget.Date{Time: since, Format: widget.Timer, Style: widget.Style{TextStyle: widget.Caption, Color: widget.Secondary, FontVariant: core.FontTabularNums, TextAlign: core.TextAlignEnd, AlignItems: widget.AlignEnd, MaxLines: 1, Width: width}}
}

func liveEmpty(words locales.Messages, asOf string) widget.View {
	return widget.Column{Style: widget.Style{Gap: 4, AlignItems: widget.AlignStart, FillWidth: true, FillHeight: true}, Children: []widget.View{
		widget.Text{Content: words.LiveNone(), Style: widget.Style{TextStyle: widget.Headline, MaxLines: 3}},
		widget.Spacer{},
		liveCompose(words),
		liveCaption(asOf, widget.Secondary),
	}}
}

// liveCompose opens the page of a new conversation. A small widget has one link alone, its entry's.
func liveCompose(words locales.Messages) widget.View {
	return widget.Row{Style: widget.Style{Gap: 4, Link: composeLink}, Children: []widget.View{
		widget.Symbol{Name: "plus", Style: widget.Style{TextStyle: widget.Caption, FontWeight: core.FontWeightSemibold}},
		widget.Text{Content: words.PhoneNewConversation(), Style: widget.Style{TextStyle: widget.Caption, FontWeight: core.FontWeightSemibold, MaxLines: 1}},
	}}
}

func (l *LiveState) widgetSmall(v liveView, list []liveSession, asOf string, stale bool) widget.View {
	if len(list) == 0 {
		return liveEmpty(v.words, asOf)
	}
	a := list[0]
	views := []widget.View{
		widget.Row{Style: widget.Style{Gap: 6}, Children: []widget.View{liveDot(a.Kind, stale), liveCaption(liveStateWord(v.words, a.Kind), widget.Secondary)}},
		widget.Text{Content: a.Title, Style: widget.Style{TextStyle: widget.Headline, MaxLines: 3}},
		widget.Spacer{},
	}
	if n := len(list) - 1; n > 0 {
		views = append(views, liveCaption(v.words.LiveMore(strconv.Itoa(n)), widget.Secondary))
	}
	last := []widget.View{liveCaptionFill(asOf, widget.AlignStart)}
	if since := a.timer(v.now); !stale && !since.IsZero() {
		last = append(last, liveTimer(since, 56))
	}
	return widget.Column{Style: widget.Style{Gap: 5, AlignItems: widget.AlignStart, FillWidth: true, FillHeight: true}, Children: append(views, widget.Row{Style: widget.Style{FillWidth: true}, Children: last})}
}

func (l *LiveState) widgetMedium(v liveView, list []liveSession, asOf string, stale bool) widget.View {
	if len(list) == 0 {
		return liveEmpty(v.words, asOf)
	}
	var rows []widget.View
	for _, a := range list[:min(len(list), liveWidgetRows)] {
		row := []widget.View{
			liveDot(a.Kind, stale),
			widget.Column{Style: widget.Style{Gap: 1, AlignItems: widget.AlignStart, FillWidth: true}, Children: []widget.View{
				widget.Text{Content: a.Title, Style: widget.Style{TextStyle: widget.Subheadline, FontWeight: core.FontWeightSemibold, MaxLines: 1}},
				liveCaption(liveStateWord(v.words, a.Kind), widget.Secondary),
			}},
		}
		if since := a.timer(v.now); !stale && !since.IsZero() {
			row = append(row, liveTimer(since, 64))
		}
		rows = append(rows, widget.Row{Style: widget.Style{Gap: 8, FillWidth: true, Link: BuildSessionDeepLink(a.ServerID, a.ID)}, Children: row})
	}
	foot := []widget.View{liveCompose(v.words), liveCaptionFill(asOf, widget.AlignEnd)}
	if n := len(list) - liveWidgetRows; n > 0 {
		foot = []widget.View{foot[0], liveCaption(v.words.LiveMore(strconv.Itoa(n)), widget.Secondary), foot[1]}
	}
	return widget.Column{Style: widget.Style{Gap: 7, AlignItems: widget.AlignStart, FillWidth: true, FillHeight: true}, Children: append(rows, widget.Spacer{}, widget.Row{Style: widget.Style{Gap: 8, FillWidth: true}, Children: foot})}
}
