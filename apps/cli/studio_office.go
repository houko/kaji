//go:build !js

package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// newStudioStaffCmd lists the people of the company. Its subcommands hire and change them.
func newStudioStaffCmd() *cobra.Command {
	var room string
	var floor int
	cmd := &cobra.Command{
		Use:   "staff",
		Short: "List and manage the people in the office",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				staff, err := cl.StudioStaff(ctx)
				if err != nil {
					return err
				}
				staff = slices.DeleteFunc(staff, func(p protocol.StudioEmployee) bool {
					return room != "" && p.Room != room || floor != 0 && p.Level != floor-1
				})
				slices.SortStableFunc(staff, func(a, b protocol.StudioEmployee) int {
					return strings.Compare(fmt.Sprintf("%d %s %03d", a.Level, a.Room, a.Seat), fmt.Sprintf("%d %s %03d", b.Level, b.Room, b.Seat))
				})
				cmdutil.PrintOutput(staff, func() {
					rows := make([][]string, 0, len(staff))
					for _, p := range staff {
						seat, duty := "head", "on"
						if p.Seat > 0 {
							seat = strconv.Itoa(p.Seat)
						}
						if p.OffDuty {
							duty = "off"
						}
						model := p.Provider
						if p.Model != "" {
							model += "/" + p.Model
						}
						rows = append(rows, []string{p.ID, p.Name, fmt.Sprintf("%dF", p.Level+1), p.Room, seat, duty, cmdutil.OrDash(model), cmdutil.FirstLine(p.Skill)})
					}
					cmdutil.PrintTable([]string{"ID", "NAME", "FLOOR", "ROOM", "SEAT", "DUTY", "MODEL", "SKILL"}, rows)
				})
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&room, "room", "", "Only this department")
	cmd.Flags().IntVar(&floor, "floor", 0, "Only this floor, counted from 1F")
	cmd.AddCommand(newStudioHireCmd(), newStudioStaffSetCmd())
	return cmd
}

type studioStaffFlags struct {
	name, room, skill, provider, model string
	floor, seat, look                  int
	duty                               bool
}

func (v *studioStaffFlags) register(cmd *cobra.Command) {
	f := cmd.Flags()
	f.StringVar(&v.room, "room", "", "Department: "+strings.Join(studioRooms, ", "))
	f.IntVar(&v.floor, "floor", 1, "Floor, counted from 1F")
	f.IntVar(&v.seat, "seat", 0, "Specialist desk (default: the first free desk)")
	f.StringVar(&v.skill, "skill", "", "What this person is good at")
	f.StringVar(&v.provider, "provider", "", "Provider this person works with (default: the lead's)")
	f.StringVar(&v.model, "model", "", "Model this person works with")
	f.IntVar(&v.look, "look", 0, "Appearance (1–24)")
}

// apply changes only the settings passed as flags.
func (v *studioStaffFlags) apply(changed func(string) bool, p protocol.StudioEmployee) (protocol.StudioEmployee, error) {
	before, edited := p, false
	set := func(name string, change func()) {
		if changed(name) {
			change()
			edited = true
		}
	}
	set("name", func() { p.Name = v.name })
	set("room", func() { p.Room = v.room })
	set("skill", func() { p.Skill = v.skill })
	set("provider", func() {
		p.Provider = strings.ToLower(strings.TrimSpace(v.provider))
		if p.Provider != before.Provider {
			// Models belong to a provider.
			p.Model = ""
		}
	})
	set("model", func() { p.Model = strings.TrimSpace(v.model) })
	set("floor", func() { p.Level, p.Upper = v.floor-1, v.floor > 1 })
	set("seat", func() { p.Seat = v.seat })
	set("look", func() { p.Look = v.look - 1 })
	set("on-duty", func() { p.OffDuty = !v.duty })
	if !edited {
		return p, errors.New("nothing to change; pass at least one setting flag")
	}
	if changed("room") && !slices.Contains(studioRooms, p.Room) {
		return p, fmt.Errorf("unknown room %q (use %s)", p.Room, strings.Join(studioRooms, ", "))
	}
	if changed("look") && (v.look < 1 || v.look > 24) {
		return p, errors.New("--look must be 1–24")
	}
	if before.ID != "" && before.Seat == 0 && (changed("provider") || changed("model")) {
		return p, errors.New("a head works with the model of its bot; change it with kaji bot set")
	}
	// A desk number belongs to its room, so a move takes the first free desk.
	if (p.Room != before.Room || p.Level != before.Level) && !changed("seat") {
		p.Seat = 0
	}
	return p, nil
}

func newStudioHireCmd() *cobra.Command {
	var v studioStaffFlags
	cmd := &cobra.Command{
		Use:   "hire <name>",
		Short: "Hire a specialist into a free desk",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.ProviderCheckTimeout, func(ctx context.Context, cl *client.Client) error {
				staff, err := cl.StudioStaff(ctx)
				if err != nil {
					return err
				}
				p, err := v.apply(cmd.Flags().Changed, protocol.StudioEmployee{Name: args[0], Look: protocol.DefaultStudioHireLook(v.room, staff)})
				if err != nil {
					return err
				}
				return v.save(ctx, cl, p)
			})
		},
	}
	v.register(cmd)
	_ = cmd.MarkFlagRequired("room")
	_ = cmd.MarkFlagRequired("skill")
	return cmd
}

func newStudioStaffSetCmd() *cobra.Command {
	var v studioStaffFlags
	cmd := &cobra.Command{
		Use:   "set <employee>",
		Short: "Change a person's desk, skill, model, look or duty",
		Long:  "Change only the settings passed as flags. Another provider also clears the model, unless --model is given too. The employee is an ID, an ID prefix or an exact name. People on an assignment cannot be changed, and heads are renamed with kaji bot set.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.ProviderCheckTimeout, func(ctx context.Context, cl *client.Client) error {
				staff, err := cl.StudioStaff(ctx)
				if err != nil {
					return err
				}
				p, err := matchEmployee(staff, args[0])
				if err != nil {
					return err
				}
				if p, err = v.apply(cmd.Flags().Changed, p); err != nil {
					return err
				}
				return v.save(ctx, cl, p)
			})
		},
	}
	v.register(cmd)
	cmd.Flags().StringVar(&v.name, "name", "", "New name")
	cmd.Flags().BoolVar(&v.duty, "on-duty", true, "Available for new work (--on-duty=false sends the person home)")
	return cmd
}

// save checks the provider and model the flags name and saves p. Without a provider of p's own the model is for the lead's, which may be another one with every assignment.
func (v *studioStaffFlags) save(ctx context.Context, cl *client.Client, p protocol.StudioEmployee) error {
	if p.Provider != "" && (v.provider != "" || v.model != "") {
		if err := cmdutil.CheckProviderAndModel(ctx, cl, p.Provider, p.Model, ""); err != nil {
			return err
		}
	}
	saved, err := cl.Employ(ctx, p)
	if err != nil {
		return err
	}
	cmdutil.PrintOutput(saved, func() {
		fmt.Println(saved.ID)
		if !cmdutil.FlagQuiet {
			fmt.Printf("%s  %dF %s, desk %d\n", saved.Name, saved.Level+1, saved.Room, saved.Seat)
		}
	})
	return nil
}

func matchEmployee(staff []protocol.StudioEmployee, ref string) (protocol.StudioEmployee, error) {
	var found []protocol.StudioEmployee
	for _, p := range staff {
		if p.ID == ref {
			return p, nil
		}
		if ref != "" && (strings.HasPrefix(p.ID, ref) || strings.HasPrefix(p.ID, "employee-"+ref) || strings.EqualFold(p.Name, ref)) {
			found = append(found, p)
		}
	}
	switch len(found) {
	case 0:
		return protocol.StudioEmployee{}, fmt.Errorf("employee not found: %s (see kaji studio staff)", ref)
	case 1:
		return found[0], nil
	}
	return protocol.StudioEmployee{}, fmt.Errorf("employee %q is ambiguous, use the ID from kaji studio staff", ref)
}

func newStudioLimitsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "limits",
		Short: "Show the monthly budget, daily turn and department limits",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				op, err := cl.StudioOperations(ctx)
				if err != nil {
					return err
				}
				printStudioLimits(op.Limits)
				return nil
			})
		},
	}
	cmd.AddCommand(newStudioLimitsSetCmd())
	return cmd
}

// studioLimitText spells out that zero means no ceiling.
func studioLimitText(v protocol.StudioLimits) (month, daily string) {
	month, daily = "none", "none"
	if v.MonthlyUSD > 0 {
		month = fmt.Sprintf("$%.2f", v.MonthlyUSD)
	}
	if v.DailyTurns > 0 {
		daily = strconv.Itoa(v.DailyTurns) + " turns"
	}
	return month, daily
}

func printStudioLimits(v protocol.StudioLimits) {
	cmdutil.PrintOutput(v, func() {
		month, daily := studioLimitText(v)
		fmt.Printf("Monthly budget:  %s\nDaily turns:     %s\n", month, daily)
		if v.PracticePaused {
			fmt.Println("Daily practice:  paused")
		}
		for _, room := range slices.Sorted(maps.Keys(v.Departments)) {
			fmt.Printf("%-16s $%.2f per month\n", room+":", v.Departments[room])
		}
	})
}

type studioLimitFlags struct {
	monthly     float64
	daily       int
	departments []string
	paused      bool
}

func (v studioLimitFlags) apply(changed func(string) bool, l protocol.StudioLimits) (protocol.StudioLimits, error) {
	edited := false
	if changed("monthly") {
		l.MonthlyUSD, edited = v.monthly, true
	}
	if changed("daily-turns") {
		l.DailyTurns, edited = v.daily, true
	}
	if changed("pause-practice") {
		l.PracticePaused, edited = v.paused, true
	}
	if changed("department") {
		l.Departments, edited = maps.Clone(l.Departments), true
		if l.Departments == nil {
			l.Departments = map[string]float64{}
		}
		for _, entry := range v.departments {
			room, amount, _ := strings.Cut(entry, "=")
			usd, err := strconv.ParseFloat(strings.TrimSpace(amount), 64)
			if room = strings.TrimSpace(room); err != nil || !slices.Contains(studioRooms, room) || !protocol.ValidStudioBudget(usd) {
				return l, fmt.Errorf("invalid department limit %q, expected room=USD", entry)
			}
			if usd == 0 {
				delete(l.Departments, room)
			} else {
				l.Departments[room] = usd
			}
		}
	}
	if !edited {
		return l, errors.New("nothing to change; pass at least one setting flag")
	}
	return l, nil
}

func newStudioLimitsSetCmd() *cobra.Command {
	var v studioLimitFlags
	cmd := &cobra.Command{
		Use:   "set",
		Short: "Change company limits",
		Long:  "Change only the limits passed as flags. Zero removes a limit.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				op, err := cl.StudioOperations(ctx)
				if err != nil {
					return err
				}
				next, err := v.apply(cmd.Flags().Changed, op.Limits)
				if err != nil {
					return err
				}
				saved, err := cl.SetStudioLimits(ctx, next)
				if err != nil {
					return err
				}
				printStudioLimits(saved)
				return nil
			})
		},
	}
	f := cmd.Flags()
	f.Float64Var(&v.monthly, "monthly", 0, "Monthly budget in USD")
	f.IntVar(&v.daily, "daily-turns", 0, "Turns per day")
	f.StringArrayVar(&v.departments, "department", nil, "Monthly budget of one department as room=USD (repeatable)")
	f.BoolVar(&v.paused, "pause-practice", false, "Pause the daily practice (--pause-practice=false resumes it)")
	return cmd
}

func newStudioReportsCmd() *cobra.Command {
	var limit int
	cmd := &cobra.Command{
		Use:   "reports",
		Short: "Show the live status report and saved morning, evening and weekly reports",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if limit < 0 {
				return errors.New("--limit must not be negative")
			}
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				reports, err := cl.StudioReports(ctx)
				if err != nil {
					return err
				}
				if limit > 0 && len(reports) > limit {
					reports = reports[:limit]
				}
				cmdutil.PrintOutput(reports, func() {
					rows := make([][]string, 0, len(reports))
					for _, r := range reports {
						rows = append(rows, []string{r.At.Local().Format("2006-01-02 15:04"), r.Period, strconv.Itoa(len(r.Jobs)), strconv.Itoa(r.Completed), fmt.Sprintf("%d/%d", r.Passed, r.Checked), fmt.Sprintf("$%.2f", r.USD)})
					}
					cmdutil.PrintTable([]string{"AT", "PERIOD", "JOBS", "DONE", "CHECKS PASSED", "COST"}, rows)
					if len(reports) == 0 || len(reports[0].Jobs) == 0 {
						return
					}
					rows = nil
					for _, j := range reports[0].Jobs {
						rows = append(rows, []string{j.ItemID, string(j.Status), j.Phase, j.Lead, cmdutil.FirstLine(j.Title)})
					}
					fmt.Println()
					cmdutil.PrintTable([]string{"ID", "STATUS", "PHASE", "LEAD", "BRIEF"}, rows)
				})
				return nil
			})
		},
	}
	cmd.Flags().IntVar(&limit, "limit", 10, "Newest reports to show, 0 for all")
	return cmd
}
