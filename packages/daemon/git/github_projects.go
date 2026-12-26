//go:build !js

package git

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// maxProjectItems bounds what is read of a project; GitHub returns 100 items at a time.
	maxProjectItems = 500
	// projectStatusField is the field that the columns of a project's board view stand for.
	projectStatusField = "Status"
)

// GitHubProject is a GitHub project with its items as they are now.
type GitHubProject struct {
	ID, Title, URL string
	// FieldID and Options are those of the Status field.
	FieldID string
	Options []GitHubProjectOption
	Items   []GitHubProjectItem
	// Complete means that Items holds all that are not archived.
	Complete bool
}

type GitHubProjectOption struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// GitHubProjectItem is an issue or a draft in a project. Pull requests are left out.
type GitHubProjectItem struct {
	ID string
	// Status is the name of its option, empty without one, and StatusAt when it was set.
	Status   string
	StatusAt time.Time
	// Issue is nil for a draft, which has nothing but the title and the body.
	Issue       *protocol.ForgeIssue
	Title, Body string
	// Outside means that somebody who is no member of the repository wrote the issue.
	Outside bool
}

const (
	ghProjectsQuery = `query($owner: String!) {
  repositoryOwner(login: $owner) { ... on ProjectV2Owner { projectsV2(first: 100) { nodes { number title url closed } } } }
}`
	ghProjectQuery = `query($owner: String!, $number: Int!, $field: String!, $after: String) {
  repositoryOwner(login: $owner) { ... on ProjectV2Owner { projectV2(number: $number) {
    id title url
    field(name: $field) { ... on ProjectV2SingleSelectField { id options { id name } } }
    items(first: 100, after: $after) {
      pageInfo { hasNextPage endCursor }
      nodes {
        id isArchived
        fieldValueByName(name: $field) { ... on ProjectV2ItemFieldSingleSelectValue { name updatedAt } }
        content {
          __typename
          ... on DraftIssue { title body }
          ... on Issue { number title body url state updatedAt authorAssociation author { login } }
        }
      }
    }
  } } }
}`
	ghProjectStatusMutation = `mutation($project: ID!, $item: ID!, $field: ID!, $option: String!) {
  updateProjectV2ItemFieldValue(input: {projectId: $project, itemId: $item, fieldId: $field, value: {singleSelectOptionId: $option}}) { projectV2Item { id } }
}`
	ghContentIDQuery = `query($url: URI!) {
  resource(url: $url) { ... on Issue { id } }
}`
	ghProjectAddIssueMutation = `mutation($project: ID!, $content: ID!) {
  addProjectV2ItemById(input: {projectId: $project, contentId: $content}) { item { id } }
}`
	ghProjectAddDraftMutation = `mutation($project: ID!, $title: String!, $body: String) {
  addProjectV2DraftIssue(input: {projectId: $project, title: $title, body: $body}) { projectItem { id } }
}`
)

// GitHubProjects lists the open projects of owner, or of the owner of cwd's repository when that is empty.
func (s *Service) GitHubProjects(ctx context.Context, cwd, owner string) ([]protocol.BoardProject, error) {
	host, repoOwner, _, err := githubForge{svc: s}.githubTarget(ctx, cwd)
	if owner == "" {
		if err != nil {
			return nil, err
		}
		owner = repoOwner
	}
	var out struct {
		RepositoryOwner *struct {
			ProjectsV2 struct {
				Nodes []struct {
					Number int
					Title  string
					URL    string
					Closed bool
				}
			}
		}
	}
	if err := githubProjectGraphQL(ctx, cwd, host, ghProjectsQuery, map[string]any{"owner": owner}, &out); err != nil {
		return nil, err
	}
	if out.RepositoryOwner == nil {
		return nil, fmt.Errorf("GitHub has no user or organization %s", owner)
	}
	list := []protocol.BoardProject{}
	for _, p := range out.RepositoryOwner.ProjectsV2.Nodes {
		if !p.Closed {
			list = append(list, protocol.BoardProject{Host: cmp.Or(host, "github.com"), Owner: owner, Number: p.Number, Title: p.Title, URL: p.URL})
		}
	}
	return list, nil
}

// ParseGitHubProject reads what names a project: its number for one of the owner of cwd's repository, owner/number, or its page.
func (s *Service) ParseGitHubProject(ctx context.Context, cwd, ref string) (protocol.BoardProject, error) {
	ref = strings.TrimSpace(ref)
	invalid := fmt.Errorf("%q is not a GitHub project; write it as its number, owner/number or the address of its page", ref)
	host, owner, number := "", "", strings.TrimPrefix(ref, "#")
	if u, err := url.Parse(ref); err == nil && u.Host != "" {
		parts := strings.Split(strings.Trim(u.Path, "/"), "/")
		if len(parts) < 4 || parts[0] != "orgs" && parts[0] != "users" || parts[2] != "projects" {
			return protocol.BoardProject{}, invalid
		}
		host, owner, number = strings.ToLower(u.Host), parts[1], parts[3]
	} else if o, n, ok := strings.Cut(ref, "/"); ok {
		owner, number = o, n
	}
	n, err := strconv.Atoi(number)
	if err != nil || n <= 0 || strings.ContainsAny(owner, "/ ") {
		return protocol.BoardProject{}, invalid
	}
	if host == "" {
		repoHost, repoOwner, _, err := githubForge{svc: s}.githubTarget(ctx, cwd)
		if owner == "" && err != nil {
			return protocol.BoardProject{}, err
		}
		host, owner = cmp.Or(repoHost, "github.com"), cmp.Or(owner, repoOwner)
	}
	return protocol.BoardProject{Host: host, Owner: owner, Number: n}, nil
}

// ReadGitHubProject reads p with its items.
func (s *Service) ReadGitHubProject(ctx context.Context, cwd string, p protocol.BoardProject) (GitHubProject, error) {
	var out GitHubProject
	vars := map[string]any{"owner": p.Owner, "number": p.Number, "field": projectStatusField}
	for {
		var page struct {
			RepositoryOwner *struct {
				ProjectV2 *struct {
					ID, Title, URL string
					Field          *struct {
						ID      string
						Options []GitHubProjectOption
					}
					Items struct {
						PageInfo struct {
							HasNextPage bool
							EndCursor   string
						}
						Nodes []struct {
							ID               string
							IsArchived       bool
							FieldValueByName *struct {
								Name      string
								UpdatedAt time.Time
							}
							Content *struct {
								Typename          string `json:"__typename"`
								Number            int
								Title, Body       string
								URL, State        string
								UpdatedAt         time.Time
								AuthorAssociation string
								Author            *struct{ Login string }
							}
						}
					}
				}
			}
		}
		if err := githubProjectGraphQL(ctx, cwd, p.Host, ghProjectQuery, vars, &page); err != nil {
			return out, err
		}
		if page.RepositoryOwner == nil || page.RepositoryOwner.ProjectV2 == nil {
			return out, fmt.Errorf("GitHub has no project %s/%d, or gh on this host may not see it", p.Owner, p.Number)
		}
		got := page.RepositoryOwner.ProjectV2
		if got.Field == nil || got.Field.ID == "" {
			return out, fmt.Errorf("the project %s has no field %s to tell its columns by", got.Title, projectStatusField)
		}
		out.ID, out.Title, out.URL, out.FieldID, out.Options = got.ID, got.Title, got.URL, got.Field.ID, got.Field.Options
		for _, n := range got.Items.Nodes {
			// The content of an issue that gh may not see is missing.
			if n.IsArchived || n.Content == nil {
				continue
			}
			item := GitHubProjectItem{ID: n.ID, Title: n.Content.Title, Body: n.Content.Body}
			if v := n.FieldValueByName; v != nil {
				item.Status, item.StatusAt = v.Name, v.UpdatedAt
			}
			switch n.Content.Typename {
			case "DraftIssue":
			case "Issue":
				c := n.Content
				item.Issue = &protocol.ForgeIssue{Provider: "github", Number: c.Number, Title: c.Title, Body: c.Body, URL: c.URL, State: strings.ToLower(c.State), UpdatedAt: c.UpdatedAt}
				if c.Author != nil {
					item.Issue.Author = c.Author.Login
				}
				switch c.AuthorAssociation {
				case "OWNER", "MEMBER", "COLLABORATOR":
				default:
					item.Outside = true
				}
			default:
				continue
			}
			out.Items = append(out.Items, item)
		}
		next := got.Items.PageInfo
		if !next.HasNextPage {
			out.Complete = true
			return out, nil
		}
		if len(out.Items) >= maxProjectItems || next.EndCursor == "" || next.EndCursor == vars["after"] {
			return out, nil
		}
		vars["after"] = next.EndCursor
	}
}

// SetGitHubProjectStatus gives an item of p an option of the Status field.
func (s *Service) SetGitHubProjectStatus(ctx context.Context, cwd, host string, p GitHubProject, itemID, optionID string) error {
	return githubProjectGraphQL(ctx, cwd, host, ghProjectStatusMutation, map[string]any{"project": p.ID, "item": itemID, "field": p.FieldID, "option": optionID}, nil)
}

// AddToGitHubProject adds the issue at issueURL to p, or a draft of title and body when that is empty, and returns the ID of the item. An issue that is in the project already keeps its item.
func (s *Service) AddToGitHubProject(ctx context.Context, cwd, host string, p GitHubProject, issueURL, title, body string) (string, error) {
	type item struct{ ID string }
	if issueURL == "" {
		var out struct{ AddProjectV2DraftIssue struct{ ProjectItem item } }
		err := githubProjectGraphQL(ctx, cwd, host, ghProjectAddDraftMutation, map[string]any{"project": p.ID, "title": title, "body": body}, &out)
		return out.AddProjectV2DraftIssue.ProjectItem.ID, err
	}
	var content struct{ Resource *item }
	if err := githubProjectGraphQL(ctx, cwd, host, ghContentIDQuery, map[string]any{"url": issueURL}, &content); err != nil {
		return "", err
	}
	if content.Resource == nil || content.Resource.ID == "" {
		return "", fmt.Errorf("GitHub has no issue at %s", issueURL)
	}
	var out struct{ AddProjectV2ItemByID struct{ Item item } }
	err := githubProjectGraphQL(ctx, cwd, host, ghProjectAddIssueMutation, map[string]any{"project": p.ID, "content": content.Resource.ID}, &out)
	return out.AddProjectV2ItemByID.Item.ID, err
}

// githubProjectGraphQL is githubGraphQL, which says what to do when gh may not use projects: a plain `gh auth login` does not ask for that.
func githubProjectGraphQL(ctx context.Context, cwd, host, query string, vars map[string]any, out any) error {
	err := githubGraphQL(ctx, cwd, host, query, vars, out)
	if err == nil || !strings.Contains(err.Error(), "required scopes") && !strings.Contains(err.Error(), "INSUFFICIENT_SCOPES") {
		return err
	}
	fix := "gh auth refresh -s project"
	if host != "" && host != "github.com" {
		fix += " --hostname " + host
	}
	return errors.New("gh on this host may not use projects yet; run " + fix + " there")
}
