package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
)

const maxSkillUpload = 16 << 20

func skillCommand(deps Deps) *cobra.Command {
	command := &cobra.Command{Use: "skill", Short: "Manage workspace skills"}
	addOutputFlag(command)
	var name, description, policy string
	importCmd := &cobra.Command{
		Use: "import <path-or-zip>", Short: "Import a local skill", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if hasRunTokenContext() {
				return authError("baton skill import requires a personal access token")
			}
			switch policy {
			case "abort", "overwrite", "rename", "skip":
			default:
				return usageError("--on-conflict must be abort, overwrite, rename, or skip")
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var payload bytes.Buffer
			form := multipart.NewWriter(&payload)
			for key, value := range map[string]string{"name": name, "description": description, "on_conflict": policy} {
				if err := form.WriteField(key, value); err != nil {
					return err
				}
			}
			if err := addSkillUpload(form, &payload, args[0]); err != nil {
				return withExitClass(err, errors.New(client.redact(terminalText(err.Error()))))
			}
			if err := form.Close(); err != nil {
				return err
			}
			if payload.Len() > maxSkillUpload {
				return usageError("skill upload exceeds 16 MiB")
			}
			var imported struct {
				Action string          `json:"action"`
				Skill  json.RawMessage `json:"skill"`
			}
			err = client.send(cmd.Context(), http.MethodPost, "/api/skills/import/upload", &payload, form.FormDataContentType(), &imported, nil)
			var conflict *APIError
			if errors.As(err, &conflict) && conflict.Status == http.StatusConflict {
				return fmt.Errorf("%w. Use --on-conflict=overwrite, rename, or skip", err)
			}
			if err != nil {
				return err
			}
			type skillRow struct{ ID, Name, Description string }
			return printResource(cmd, client, imported.Skill, func(rows []skillRow) error {
				return printTable(cmd, []string{"ACTION", "ID", "NAME", "DESCRIPTION"}, rows, func(row skillRow) []string {
					return []string{imported.Action, row.ID, row.Name, row.Description}
				})
			})
		},
	}
	importCmd.Flags().StringVar(&name, "name", "", "Override the skill name")
	importCmd.Flags().StringVar(&description, "description", "", "Override the skill description")
	importCmd.Flags().StringVar(&policy, "on-conflict", "abort", "Name conflict policy: abort, overwrite, rename, or skip")
	command.AddCommand(importCmd, skillListCommand(deps), skillGetCommand(deps), skillCreateCommand(deps), skillUpdateCommand(deps), skillSearchCommand(deps))
	return command
}

func skillListCommand(deps Deps) *cobra.Command {
	return &cobra.Command{
		Use: "list", Short: "List workspace skills", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var result struct {
				Skills json.RawMessage `json:"skills"`
			}
			if err := client.Do(cmd.Context(), http.MethodGet, "/api/skills", nil, &result); err != nil {
				return err
			}
			type skillRow struct{ ID, Name, Description string }
			return printCollection(cmd, client, result.Skills, func(rows []skillRow) error {
				return printTable(cmd, []string{"ID", "NAME", "DESCRIPTION"}, rows, func(row skillRow) []string {
					return []string{row.ID, row.Name, row.Description}
				})
			})
		},
	}
}

func skillGetCommand(deps Deps) *cobra.Command {
	return &cobra.Command{
		Use:   "get <id>",
		Short: "Show a skill",
		Args:  uuidArgs("skill-id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodGet, "/api/skills/"+url.PathEscape(args[0]), nil, &raw); err != nil {
				return err
			}
			type skillRow struct{ ID, Name, Description string }
			return printResource(cmd, client, raw, func(rows []skillRow) error {
				return printTable(cmd, []string{"ID", "NAME", "DESCRIPTION"}, rows, func(row skillRow) []string {
					return []string{row.ID, row.Name, row.Description}
				})
			})
		},
	}
}

func skillCreateCommand(deps Deps) *cobra.Command {
	var name, description string
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a workspace skill",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(name) == "" {
				return usageError("--name is required")
			}
			content, err := readTextSource(cmd, "content", nil, true)
			if err != nil {
				return err
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodPost, "/api/skills", map[string]any{
				"name":        name,
				"description": description,
				"content":     *content,
			}, &raw); err != nil {
				return err
			}
			type skillRow struct{ ID, Name, Description string }
			return printResource(cmd, client, raw, func(rows []skillRow) error {
				return printTable(cmd, []string{"ID", "NAME", "DESCRIPTION"}, rows, func(row skillRow) []string {
					return []string{row.ID, row.Name, row.Description}
				})
			})
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "Skill name")
	cmd.Flags().StringVar(&description, "description", "", "Skill description")
	cmd.Flags().String("content", "", "SKILL.md content")
	cmd.Flags().String("content-file", "", "Read SKILL.md content from a file")
	return cmd
}

func skillUpdateCommand(deps Deps) *cobra.Command {
	var name, description string
	cmd := &cobra.Command{
		Use:   "update <id>",
		Short: "Update a workspace skill",
		Args:  uuidArgs("skill-id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			content, err := readTextSource(cmd, "content", nil, false)
			if err != nil {
				return err
			}
			payload := map[string]any{}
			if cmd.Flags().Changed("name") {
				payload["name"] = name
			}
			if cmd.Flags().Changed("description") {
				payload["description"] = description
			}
			if content != nil {
				payload["content"] = *content
			}
			if len(payload) == 0 {
				return emptyUpdateError("--name", "--description", "--content", "--content-file")
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodPatch, "/api/skills/"+url.PathEscape(args[0]), payload, &raw); err != nil {
				return err
			}
			type skillRow struct{ ID, Name, Description string }
			return printResource(cmd, client, raw, func(rows []skillRow) error {
				return printTable(cmd, []string{"ID", "NAME", "DESCRIPTION"}, rows, func(row skillRow) []string {
					return []string{row.ID, row.Name, row.Description}
				})
			})
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "Skill name")
	cmd.Flags().StringVar(&description, "description", "", "Skill description")
	cmd.Flags().String("content", "", "SKILL.md content")
	cmd.Flags().String("content-file", "", "Read SKILL.md content from a file")
	return cmd
}

func skillSearchCommand(deps Deps) *cobra.Command {
	return &cobra.Command{
		Use:   "search <query>",
		Short: "Search workspace skills by name or description",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			query := strings.ToLower(strings.TrimSpace(args[0]))
			if query == "" {
				return usageError("search query is required")
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var result struct {
				Skills []struct {
					ID          string `json:"id"`
					Name        string `json:"name"`
					Description string `json:"description"`
				} `json:"skills"`
			}
			if err := client.Do(cmd.Context(), http.MethodGet, "/api/skills", nil, &result); err != nil {
				return err
			}
			type skillRow struct {
				ID          string `json:"id"`
				Name        string `json:"name"`
				Description string `json:"description"`
			}
			matched := make([]skillRow, 0)
			for _, sk := range result.Skills {
				if strings.Contains(strings.ToLower(sk.Name), query) || strings.Contains(strings.ToLower(sk.Description), query) {
					matched = append(matched, skillRow{ID: sk.ID, Name: sk.Name, Description: sk.Description})
				}
			}
			raw, _ := json.Marshal(matched)
			return printCollection(cmd, client, raw, func(rows []skillRow) error {
				return printTable(cmd, []string{"ID", "NAME", "DESCRIPTION"}, rows, func(row skillRow) []string {
					return []string{row.ID, row.Name, row.Description}
				})
			})
		},
	}
}

func addSkillUpload(form *multipart.Writer, payload *bytes.Buffer, path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	openSingle := func(field string, limit int64) error {
		file, err := os.OpenFile(path, os.O_RDONLY|noFollowNonblockFlags, 0)
		if err != nil {
			return err
		}
		defer file.Close()
		return writeSkillPart(form, payload, file, field, filepath.Base(path), limit)
	}
	switch {
	case info.Mode().IsRegular() && strings.EqualFold(filepath.Ext(path), ".zip"):
		return openSingle("archive", maxSkillUpload)
	case info.Mode().IsRegular() && filepath.Base(path) == "SKILL.md":
		return openSingle("files", 1<<20)
	case info.IsDir():
		absDir, err := filepath.Abs(path)
		if err != nil {
			return err
		}
		root, err := os.OpenRoot(absDir)
		if err != nil {
			return err
		}
		defer root.Close()
		opened, err := root.Stat(".")
		if err != nil || !os.SameFile(info, opened) {
			return errors.New("skill directory changed while opening")
		}
		return addSkillDirectoryUpload(form, payload, root)
	default:
		return usageError("expected a skill directory, SKILL.md, or ZIP archive")
	}
}

func addSkillDirectoryUpload(form *multipart.Writer, payload *bytes.Buffer, root *os.Root) error {
	count := 0
	return fs.WalkDir(root.FS(), ".", func(rel string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		if !entry.Type().IsRegular() {
			return usageErrorf("skill contains a non-regular file %s", rel)
		}
		count++
		if count > 513 {
			return usageError("skill upload exceeds its file count limit")
		}
		file, err := root.OpenFile(rel, os.O_RDONLY|noFollowNonblockFlags, 0)
		if err != nil {
			return err
		}
		defer file.Close()
		return writeSkillPart(form, payload, file, "files", rel, 1<<20)
	})
}

func writeSkillPart(form *multipart.Writer, payload *bytes.Buffer, file *os.File, field, rel string, limit int64) error {
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return usageError("skill upload requires regular files")
	}
	limit = min(limit, int64(maxSkillUpload-payload.Len()))
	if limit < 0 || info.Size() > limit {
		return usageError("skill upload exceeds its size limit")
	}
	part, err := form.CreateFormFile(field, filepath.Base(rel))
	if err != nil {
		return err
	}
	n, err := io.Copy(part, io.LimitReader(file, limit+1))
	if err != nil {
		return err
	}
	if n > limit {
		return usageError("skill upload exceeds its size limit")
	}
	if field == "files" {
		return form.WriteField("paths", rel)
	}
	return nil
}
