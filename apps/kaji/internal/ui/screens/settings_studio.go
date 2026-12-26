package screens

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	companydata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens/company"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Preset choices of the Studio defaults; a value saved elsewhere (the CLI, another client) joins its list.
var (
	studioTurnMinuteChoices  = []int{10, 15, 20, 30, 45, 60, 90, 120, 180, 240}
	studioCheckMinuteChoices = []int{5, 10, 15, 20, 30, 45, 60, 90, 120}
	studioSwarmChoices       = []int{2, 3, 4, 6, 8, 12, 16, 24, 32, 48, 64}
)

// studioWorkLanguages are the languages sessions can write in, after following the owner's language.
func studioWorkLanguages(cx *core.Scope) []ui.Option[string] {
	return []ui.Option[string]{
		{Value: "", LabelFunc: func() string { return locales.ShellOnboardWorkLanguageOwner(cx) }, TestID: "settings-studio-language-owner"},
		{Value: "en", Label: "English", TestID: "settings-studio-language-en"},
		{Value: "zh-Hans", Label: "简体中文", TestID: "settings-studio-language-zh-Hans"},
		{Value: "ja", Label: "日本語", TestID: "settings-studio-language-ja"},
	}
}

// studioStageName names a cycle stage by the room that hosts it in the company: the room's title on the floor the stage lands on, and Finance for the last stage.
func studioStageName(cx *core.Scope, p protocol.StudioProfile, stage int) string {
	if stage == len(protocol.StudioCycle)-1 {
		return locales.StudioFinance(cx)
	}
	id := protocol.StudioCycle[stage].Room
	for _, r := range companydata.Rooms {
		if r.ID == id {
			return companydata.StudioFloorRoom(p.Kind, r, p.StageLevel(stage)).Title(cx)
		}
	}
	return id
}

// settingsStudio edits the connected host's company profile: its type, size and work language, the defaults of new commissions, the practice office's hour and the names of the stage heads. Every change saves the whole profile at the revision it was read at, so a change from another client in between is refused and shown here, and the section reads the host's company again.
func settingsStudio(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	company := app.StudioCompany
	profile := company.Profile.Get
	busy := core.NewSignal(cx, false)
	failure := core.NewSignal(cx, "")
	locked := func() bool { return !company.CanEdit() || busy.Get() }
	save := func(change func(*protocol.StudioProfile)) {
		if !company.CanEdit() || busy.GetUntracked() {
			return
		}
		p := company.Profile.GetUntracked()
		leads := make([]string, len(protocol.StudioCycle))
		for i := range leads {
			leads[i] = p.Lead(i)
		}
		p.Leads = leads
		change(&p)
		// A smaller room or swarm takes the defaults that no longer fit down with it.
		p.Seats = min(p.Seats, p.Hires)
		p.SwarmParallel = min(p.SwarmParallel, p.SwarmMembers)
		if err := p.Validate(); err != nil {
			failure.Set(err.Error())
			return
		}
		busy.Set(true)
		failure.Set("")
		company.Save(p, func(_ protocol.StudioProfile, err error) {
			busy.Set(false)
			if err != nil {
				failure.Set(err.Error())
			}
		})
	}
	numbers := func(from, to int) []int {
		out := make([]int, 0, to-from+1)
		for n := from; n <= to; n++ {
			out = append(out, n)
		}
		return out
	}
	plain := func(v int) string { return strconv.Itoa(v) }
	// choice is a row whose select picks one of choices, with the current value added when it is not one of them.
	choice := func(id string, title func(*core.Scope) string, detail func() string, value func() int, choices func() []int, label func(int) string, set func(*protocol.StudioProfile, int)) core.Node {
		row := motion.FormRow{
			TitleFunc:  func() string { return title(cx) },
			DetailFunc: detail,
			Control: motion.Select[int]{
				TestID:    "settings-studio-" + id,
				LabelFunc: func() string { return title(cx) },
				Value:     value,
				Disabled:  locked,
				OptionsFunc: func() []ui.Option[int] {
					options := limitOptions(choices(), value(), label)
					for i := range options {
						options[i].TestID = fmt.Sprintf("settings-studio-%s-%d", id, options[i].Value)
					}
					return options
				},
				OnChange: func(v int) { save(func(p *protocol.StudioProfile) { set(p, v) }) },
			},
		}
		return settingItem(cx, app, "studio."+id, row)
	}
	note := func() string {
		switch {
		case !company.Supported():
			return locales.SettingsStudioUnsupported(cx)
		case !company.CanEdit():
			return locales.SettingsStudioReadOnly(cx)
		}
		return ""
	}

	kinds := func() []ui.Option[string] {
		out := make([]ui.Option[string], 0, len(protocol.StudioKinds))
		for _, kind := range protocol.StudioKinds {
			title := studioKindTitle(kind)
			out = append(out, ui.Option[string]{Value: kind, LabelFunc: func() string { return title(cx) }, TestID: "settings-studio-kind-" + kind})
		}
		return out
	}
	companySection := motion.FormSection{
		TestID:     "settings-studio",
		TitleFunc:  sectionTitle(cx, locales.SettingsStudioCompany),
		FooterFunc: note,
		Children: []core.Node{
			settingItem(cx, app, "studio.kind", motion.FormRow{
				TitleFunc:  func() string { return locales.ShellOnboardCompanyType(cx) },
				DetailFunc: func() string { return studioKindBlurb(profile().Kind)(cx) },
				Control: motion.Select[string]{
					TestID:    "settings-studio-kind",
					LabelFunc: func() string { return locales.ShellOnboardCompanyType(cx) },
					Value:     func() string { return profile().Kind },
					Disabled:  locked,
					Options:   kinds(),
					OnChange:  func(v string) { save(func(p *protocol.StudioProfile) { p.Kind = v }) },
				},
			}),
			choice("floors", locales.ShellOnboardFloors, nil, func() int { return profile().Floors }, func() []int { return numbers(1, protocol.StudioFloors) }, plain, func(p *protocol.StudioProfile, v int) { p.Floors = v }),
			choice("specialists", locales.ShellOnboardSpecialists, func() string { return locales.ShellOnboardHeadcount(cx, profile().Headcount()) }, func() int { return profile().Hires }, func() []int { return numbers(1, protocol.MaxStudioHires) }, plain, func(p *protocol.StudioProfile, v int) { p.Hires = v }),
			settingItem(cx, app, "studio.language", motion.FormRow{
				TitleFunc: func() string { return locales.ShellOnboardWorkLanguage(cx) },
				Control: motion.Select[string]{
					TestID:    "settings-studio-language",
					LabelFunc: func() string { return locales.ShellOnboardWorkLanguage(cx) },
					Value:     func() string { return profile().Language },
					Disabled:  locked,
					Options:   studioWorkLanguages(cx),
					OnChange:  func(v string) { save(func(p *protocol.StudioProfile) { p.Language = v }) },
				},
			}),
		},
	}
	minutes := func(v int) string { return locales.SettingsLimitsMinutes(cx, v) }
	commissions := motion.FormSection{
		TitleFunc: func() string { return locales.SettingsStudioCommissions(cx) },
		Children: []core.Node{
			choice("seats", locales.SettingsStudioSeats, nil, func() int { return profile().Seats }, func() []int { return numbers(1, profile().Hires) }, plain, func(p *protocol.StudioProfile, v int) { p.Seats = v }),
			choice("turn-minutes", locales.SettingsStudioTurnMinutes, func() string { return locales.SettingsStudioTurnMinutesDetail(cx) }, func() int { return profile().TurnMinutes }, func() []int { return studioTurnMinuteChoices }, minutes, func(p *protocol.StudioProfile, v int) { p.TurnMinutes = v }),
			choice("check-minutes", locales.StudioCheckMinutes, nil, func() int { return profile().CheckMinutes }, func() []int { return studioCheckMinuteChoices }, minutes, func(p *protocol.StudioProfile, v int) { p.CheckMinutes = v }),
			choice("repairs", locales.StudioRepairs, nil, func() int { return profile().Repairs }, func() []int { return numbers(1, protocol.MaxStudioRepairs) }, func(v int) string { return locales.SettingsStudioRepairRounds(cx, v) }, func(p *protocol.StudioProfile, v int) { p.Repairs = v }),
			choice("swarm-members", locales.SettingsStudioSwarmMembers, nil, func() int { return profile().SwarmMembers }, func() []int { return studioSwarmChoices }, plain, func(p *protocol.StudioProfile, v int) { p.SwarmMembers = v }),
			choice("swarm-parallel", locales.SettingsStudioSwarmParallel, nil, func() int { return profile().SwarmParallel }, func() []int {
				members := profile().SwarmMembers
				return slices.DeleteFunc(append([]int{1}, studioSwarmChoices...), func(n int) bool { return n > members })
			}, plain, func(p *protocol.StudioProfile, v int) { p.SwarmParallel = v }),
		},
	}

	// Each head's name is edited in place and saved when the field is left or submitted; an empty name puts back the saved one.
	var heads []core.Node
	for i := range protocol.StudioCycle {
		last := company.Profile.GetUntracked().Lead(i)
		text := core.NewSignal(cx, last)
		// A name saved here or by another client replaces the field; a change to anything else keeps what is being typed.
		cx.Effect(func() {
			if name := profile().Lead(i); name != last {
				last = name
				cx.Untrack(func() { text.Set(name) })
			}
		})
		commit := func() {
			name := strings.TrimSpace(text.GetUntracked())
			saved := company.Profile.GetUntracked().Lead(i)
			if name == "" || name == saved {
				text.Set(saved)
				return
			}
			save(func(p *protocol.StudioProfile) { p.Leads[i] = name })
		}
		label := func() string { return fmt.Sprintf("%02d · %s", i+1, studioStageName(cx, profile(), i)) }
		heads = append(heads, core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(170), MinWidth: core.Pt(0), Gap: 4}, Children: []core.Node{
			core.Text{ContentFunc: label, MaxLines: 1, Style: core.Style{FontSize: 11.5}, StyleFunc: theme.Colored(colors.Muted)},
			motion.Input{
				TestID:    fmt.Sprintf("settings-studio-lead-%d", i),
				Value:     text.Get,
				OnChange:  text.Set,
				OnBlur:    commit,
				OnSubmit:  func(string) { commit() },
				LabelFunc: label,
				Disabled:  locked,
				MaxLength: protocol.MaxStudioLeadName,
			},
		}})
	}
	office := motion.FormSection{
		TitleFunc: func() string { return locales.SettingsStudioOffice(cx) },
		Children: []core.Node{
			choice("practice-hour", locales.SettingsStudioPracticeHour, nil, func() int { return profile().PracticeHour }, func() []int { return numbers(0, 23) }, func(v int) string { return fmt.Sprintf("%02d:00", v) }, func(p *protocol.StudioProfile, v int) { p.PracticeHour = v }),
			settingItem(cx, app, "studio.leads", motion.FormRow{
				TitleFunc:  func() string { return locales.SettingsStudioLeads(cx) },
				DetailFunc: func() string { return locales.SettingsStudioLeadsDetail(cx) },
				Below:      core.View{TestID: "settings-studio-leads", Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 10, Margin: core.Edges{Top: 8}}, Children: heads},
			}),
		},
	}
	return core.Group{
		core.Show{
			When: func() bool { return failure.Get() != "" },
			Then: func(cx *core.Scope) core.Node {
				return core.View{TestID: "settings-studio-error", Children: []core.Node{theme.Textf(failure.Get, 12.5, ui.Regular, colors.Danger)}}
			},
		},
		companySection,
		commissions,
		office,
	}
}
