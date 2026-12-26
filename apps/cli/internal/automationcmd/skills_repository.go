//go:build !js

package automationcmd

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

var skillProblems = map[string]string{
	protocol.SkillProblemName:     "its name, or that of a file in it, cannot be used",
	protocol.SkillProblemBundled:  "Kaji comes with a skill of that name",
	protocol.SkillProblemTaken:    "another skill of that name is installed",
	protocol.SkillProblemEdited:   "it was changed on this computer, or has a file of yours where the repository has one; remove it first to install it again",
	protocol.SkillProblemTwice:    "another skill of the repository has the same name",
	protocol.SkillProblemTooLarge: "it has too many or too large files",
}

// repositorySkillCommands adds the skills of repositories to `kaji skill`.
func repositorySkillCommands() []*cobra.Command {
	printList := func(list []protocol.RepositorySkill) {
		cmdutil.PrintOutput(list, func() {
			if len(list) == 0 {
				fmt.Println("No skill is installed from a repository.")
			}
			for _, s := range list {
				note := ""
				if s.Edited {
					note = "  (changed on this computer)"
				}
				fmt.Printf("%-24s %.10s  %s  %s%s\n", s.Name, s.Commit, s.CommittedAt.Format(time.DateOnly), s.Repository, note)
			}
		})
	}

	var ref string
	var all, yes bool
	addCmd := &cobra.Command{
		Use:     "add <repository> [skill...]",
		Short:   "Show the skills of a repository and install some of them",
		Long:    "Show what is in the skills of a repository and, after a question, install them for every agent. A repository is owner/repo on GitHub, with a folder after it or not, the page of a folder there, the page or the command of a skill on skills.sh, or any address git understands. Exactly the commit that was shown is installed; nothing in it runs. Adding a skill again updates it.",
		Example: "  kaji skill add anthropics/skills\n  kaji skill add anthropics/skills pdf docx\n  kaji skill add anthropics/skills@pdf\n  kaji skill add acme/office/skills/tables --ref v2",
		Args:    cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(2*protocol.RepositorySkillTimeout, func(ctx context.Context, cl *client.Client) error {
				review, err := cl.ReviewRepositorySkills(ctx, protocol.RepositorySkillReviewRequest{Source: args[0], Ref: ref})
				if err != nil {
					return err
				}
				names := args[1:]
				if all || len(names) == 0 && len(review.Skills) == 1 {
					names = nil
					for _, s := range review.Skills {
						if s.Problem == "" || !all {
							names = append(names, s.Name)
						}
					}
				}
				if len(names) == 0 {
					cmdutil.PrintOutput(review, func() { printReviewedSkills(review, false) })
					if cmdutil.OutputFormat() == cmdutil.FormatTable {
						fmt.Println("\nName the skills to install, or pass --all.")
					}
					return nil
				}
				var picked []protocol.SkillUnderReview
				for _, name := range names {
					i := slices.IndexFunc(review.Skills, func(s protocol.SkillUnderReview) bool { return s.Name == name || s.Path == name })
					if i < 0 {
						return fmt.Errorf("the repository has no skill named %s", name)
					}
					if s := review.Skills[i]; s.Problem != "" {
						return fmt.Errorf("%s cannot be installed: %s", s.Name, cmdutil.FirstNonEmpty(skillProblems[s.Problem], s.Problem))
					}
					picked = append(picked, review.Skills[i])
				}
				if !yes {
					if cmdutil.OutputFormat() != cmdutil.FormatTable {
						return errors.New("pass --yes to install with this output format")
					}
					review.Skills = picked
					printReviewedSkills(review, true)
					fmt.Println()
					if !cmdutil.Confirm("Sessions will follow what is written there. Install it?") {
						return errors.New("nothing was installed (pass --yes to skip the question)")
					}
				}
				req := protocol.RepositorySkillAddRequest{Repository: review.Repository, Folder: review.Folder, Ref: review.Ref, Commit: review.Commit}
				for _, s := range picked {
					req.Paths = append(req.Paths, s.Path)
				}
				list, err := cl.AddRepositorySkills(ctx, req)
				if err != nil {
					return err
				}
				printList(list)
				return nil
			})
		},
	}
	addCmd.Flags().StringVar(&ref, "ref", "", "Branch, tag or whole commit ID (default: the default branch)")
	addCmd.Flags().BoolVar(&all, "all", false, "Install every skill of the repository that can be installed")
	addCmd.Flags().BoolVarP(&yes, "yes", "y", false, "Install without showing the skills and asking")

	addedCmd := &cobra.Command{
		Use:   "added",
		Short: "List the skills installed from repositories",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(15*time.Second, func(ctx context.Context, cl *client.Client) error {
				list, err := cl.RepositorySkills(ctx)
				if err != nil {
					return err
				}
				printList(list)
				return nil
			})
		},
	}

	var removeYes bool
	removeCmd := &cobra.Command{
		Use:   "remove <skill>",
		Short: "Delete a skill that was installed from a repository",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !removeYes && !cmdutil.Confirm("Delete the folders of "+args[0]+", with any changes made in them?") {
				return errors.New("nothing was deleted (pass --yes to skip the question)")
			}
			return cmdutil.WithClient(30*time.Second, func(ctx context.Context, cl *client.Client) error {
				list, err := cl.RemoveRepositorySkill(ctx, args[0])
				if err != nil {
					return err
				}
				printList(list)
				return nil
			})
		},
	}
	removeCmd.Flags().BoolVarP(&removeYes, "yes", "y", false, "Skip the question")
	return []*cobra.Command{addCmd, addedCmd, removeCmd}
}

// printReviewedSkills lists the skills of a review, with everything in them when full is set.
func printReviewedSkills(r protocol.RepositorySkillReview, full bool) {
	fmt.Printf("%s at %.10s of %s\n", r.Repository, r.Commit, r.CommittedAt.Format(time.DateOnly))
	for _, s := range r.Skills {
		fmt.Printf("\n%s  %s\n", s.Name, s.Description)
		switch {
		case s.Problem != "":
			fmt.Printf("  cannot be installed: %s\n", cmdutil.FirstNonEmpty(skillProblems[s.Problem], s.Problem))
		case s.InstalledCommit != "" && len(s.Changes) == 0:
			fmt.Println("  installed, up to date")
		case s.InstalledCommit != "":
			fmt.Printf("  installed at %.10s; changes: %s\n", s.InstalledCommit, strings.Join(s.Changes, " "))
		}
		if !full {
			continue
		}
		for _, f := range s.Files {
			kind := ""
			if f.Executable {
				kind = ", can be run"
			}
			fmt.Printf("  %s (%d bytes%s)\n", f.Path, f.Size, kind)
			if f.Omitted {
				fmt.Println("    not shown: no text, or too long")
				continue
			}
			for line := range strings.Lines(f.Text) {
				fmt.Println("    | " + strings.TrimRight(line, "\r\n"))
			}
		}
	}
}
