package daemon

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"baton/server/pkg/protocol"
)

var draftPrefix = regexp.MustCompile(`(?i)^\s*(?:\[(?:draft|wip)\]|\((?:draft|wip)\)|(?:draft|wip):)\s*`)

func markPullRequestReady(ctx context.Context, in protocol.ReadyPullRequestRequest) error {
	return markPullRequestReadyWithClient(ctx, in, &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }})
}

func markPullRequestReadyWithClient(ctx context.Context, in protocol.ReadyPullRequestRequest, client *http.Client) error {
	if in.Number < 1 || !validRepositoryPath(in.Repo) {
		return errors.New("invalid pull request")
	}

	var info remoteRepoInfo
	info.Provider = in.Provider
	info.Host = in.Provider + ".com"
	if in.URL != "" {
		u, err := url.Parse(in.URL)
		if err != nil {
			return errors.New("invalid pull request URL")
		}
		info.Host = u.Host
		info.Owner, info.Repo, _ = strings.Cut(in.Repo, "/")
		if _, err := info.checkedPR(in.URL); err != nil || !strings.HasSuffix(u.Path, fmt.Sprintf("/%d", in.Number)) {
			return errors.New("invalid pull request URL")
		}
	}
	switch in.Provider {
	case "github":
		info.Token = cmp.Or(strings.TrimSpace(in.Env["GITHUB_TOKEN"]), strings.TrimSpace(in.Env["GH_TOKEN"]))
		if info.Token == "" {
			return errors.New("missing delivery credential")
		}
		base := strings.TrimRight(strings.TrimSpace(in.Env["GITHUB_API_URL"]), "/")
		if base == "" {
			base = defaultGitHubAPIURL
		}
		var pr struct {
			Draft  *bool
			NodeID string `json:"node_id"`
		}
		if err := doShipJSON(ctx, client, http.MethodGet, fmt.Sprintf("%s/repos/%s/pulls/%d", base, in.Repo, in.Number), info, nil, &pr); err != nil {
			return err
		}
		if pr.Draft == nil || pr.NodeID == "" {
			return errors.New("invalid pull request response")
		}
		if !*pr.Draft {
			return nil
		}
		query := "mutation($id:ID!){markPullRequestReadyForReview(input:{pullRequestId:$id}){pullRequest{isDraft}}}"
		payload := map[string]any{"query": query, "variables": map[string]string{"id": pr.NodeID}}
		var result struct {
			Data struct {
				MarkPullRequestReadyForReview struct{ PullRequest struct{ IsDraft *bool } }
			}
			Errors []any
		}
		endpoint := strings.TrimSuffix(base, "/api/v3") + "/graphql"
		if strings.HasSuffix(base, "/api/v3") {
			endpoint = strings.TrimSuffix(base, "/v3") + "/graphql"
		}
		if err := doShipJSON(ctx, client, http.MethodPost, endpoint, info, payload, &result); err != nil {
			return err
		}
		flag := result.Data.MarkPullRequestReadyForReview.PullRequest.IsDraft
		if len(result.Errors) != 0 || flag == nil || *flag {
			return errors.New("pull request is not ready")
		}
	case "gitlab":
		info.Token = strings.TrimSpace(in.Env["GITLAB_TOKEN"])
		if info.Token == "" {
			return errors.New("missing delivery credential")
		}
		base := strings.TrimRight(strings.TrimSpace(in.Env["GITLAB_API_URL"]), "/")
		if base == "" {
			base = defaultGitLabAPIURL
		}
		endpoint := fmt.Sprintf("%s/projects/%s/merge_requests/%d", base, url.PathEscape(in.Repo), in.Number)
		var mr struct {
			Draft *bool
			Title string
		}
		if err := doShipJSON(ctx, client, http.MethodGet, endpoint, info, nil, &mr); err != nil {
			return err
		}
		if mr.Draft == nil {
			return errors.New("invalid merge request response")
		}
		if !*mr.Draft {
			return nil
		}
		title := draftPrefix.ReplaceAllString(mr.Title, "")
		if title == "" || title == mr.Title {
			return errors.New("unrecognized draft title")
		}
		mr.Draft = nil
		if err := doShipJSON(ctx, client, http.MethodPut, endpoint, info, map[string]string{"title": title}, &mr); err != nil {
			return err
		}
		if mr.Draft == nil || *mr.Draft {
			return errors.New("merge request is not ready")
		}
	default:
		return errors.New("unsupported code host")
	}
	return nil
}
