package node

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

// Neither part may be "." or "..", because they become part of a URL path.
var repositoryName = regexp.MustCompile(`^[\w-]+/(\.?[\w-][\w.-]*|\.\.[\w.-]+)$`)

const repositoryHelp = "must be written as owner/name"

func githubToken() CredentialType {
	return CredentialType{
		Type: "github", Label: "GitHub token", Description: "Works with issues in your GitHub repositories",
		Fields: []Field{{Name: "secret", Label: "Personal access token", Type: "secret", Required: true,
			Help: "Create a fine-grained token in GitHub's developer settings. Give it read and write access to Issues, only for the repositories you need."}},
		Check: matches(`^\w+$`, "must be a GitHub token, such as github_pat_…"),
	}
}

func githubIssue(client *http.Client) Type {
	return github(client, Type{
		Type: "github_issue", Label: "GitHub Issue", Description: "Opens an issue in a repository",
		Icon: "M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18zM12 11a1 1 0 1 0 0 2 1 1 0 0 0 0-2z",
		Fields: []Field{
			{Name: "title", Label: "Title", Type: "text", Required: true},
			{Name: "body", Label: "Description", Type: "textarea", Help: "Markdown is supported."},
		},
	}, func(config map[string]any) (string, map[string]any, error) {
		return "issues", map[string]any{"title": Text(config["title"]), "body": Text(config["body"])}, nil
	})
}

func githubComment(client *http.Client) Type {
	return github(client, Type{
		Type: "github_comment", Label: "GitHub Comment", Description: "Comments on an issue or pull request",
		Icon: "M4 5h16v12h-8l-5 4v-4H4zM8 9h8M8 13h5",
		Fields: []Field{
			{Name: "number", Label: "Number", Type: "text", Required: true, Help: "The number of the issue or pull request, such as 42."},
			{Name: "body", Label: "Comment", Type: "textarea", Required: true, Help: "Markdown is supported."},
		},
	}, func(config map[string]any) (string, map[string]any, error) {
		number, err := strconv.Atoi(strings.TrimPrefix(strings.TrimSpace(Text(config["number"])), "#"))
		if err != nil || number < 1 {
			return "", nil, errors.New("number must be the number of an issue or pull request")
		}
		return "issues/" + strconv.Itoa(number) + "/comments", map[string]any{"body": Text(config["body"])}, nil
	})
}

// github completes a node that creates something in a repository. request
// returns the path inside the repository and what to send.
func github(client *http.Client, t Type, request func(config map[string]any) (path string, payload map[string]any, err error)) Type {
	t.Kind, t.Outputs = "action", []string{"main"}
	t.Fields = append([]Field{
		{Name: "credential", Label: "GitHub token", Type: "credential", Credentials: []string{"github"}, Required: true},
		{Name: "repository", Label: "Repository", Type: "text", Required: true, Help: "For example: octocat/hello-world"},
	}, t.Fields...)
	t.Check = func(config map[string]any) (string, string) {
		if name := Text(config["repository"]); !strings.Contains(name, "{{") && !repositoryName.MatchString(name) {
			return "repository", repositoryHelp
		}
		return "", ""
	}
	t.Run = func(ctx context.Context, in Input) (Result, error) {
		repository := Text(in.Config["repository"])
		if !repositoryName.MatchString(repository) {
			return Result{}, Permanent(errors.New("repository " + repositoryHelp))
		}
		path, payload, err := request(in.Config)
		if err != nil {
			return Result{}, Permanent(err)
		}
		body, err := callJSON(ctx, client, http.MethodPost, "https://api.github.com/repos/"+repository+"/"+path, map[string]string{
			"Authorization":        "Bearer " + in.Credential.Values["secret"],
			"Accept":               "application/vnd.github+json",
			"X-GitHub-Api-Version": "2026-03-10",
		}, payload)
		if err != nil {
			return Result{}, err
		}
		output := map[string]any{"id": body["id"], "url": body["html_url"]}
		if number, ok := body["number"]; ok {
			output["number"] = number
		}
		return Result{Output: output}, nil
	}
	return t
}
