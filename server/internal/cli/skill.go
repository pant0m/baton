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
	"os"
	"path/filepath"
	"strings"
	"syscall"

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
			if os.Getenv("BATON_RUN_TOKEN") != "" {
				return errors.New("baton skill import requires a personal access token")
			}
			switch policy {
			case "abort", "overwrite", "rename", "skip":
			default:
				return errors.New("--on-conflict must be abort, overwrite, rename, or skip")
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
				return errors.New(client.redact(terminalText(err.Error())))
			}
			if err := form.Close(); err != nil {
				return err
			}
			if payload.Len() > maxSkillUpload {
				return errors.New("skill upload exceeds 16 MiB")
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
	command.AddCommand(importCmd)
	return command
}

func addSkillUpload(form *multipart.Writer, payload *bytes.Buffer, path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	writePart := func(field, filename, rel string, limit int64) error {
		file, err := os.OpenFile(filename, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
		if err != nil {
			return err
		}
		defer file.Close()
		info, err := file.Stat()
		if err != nil || !info.Mode().IsRegular() {
			return errors.New("skill upload requires regular files")
		}
		limit = min(limit, int64(maxSkillUpload-payload.Len()))
		if info.Size() > limit {
			return errors.New("skill upload exceeds its size limit")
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
			return errors.New("skill upload exceeds its size limit")
		}
		if field == "files" {
			return form.WriteField("paths", rel)
		}
		return nil
	}
	switch {
	case info.Mode().IsRegular() && strings.EqualFold(filepath.Ext(path), ".zip"):
		return writePart("archive", path, filepath.Base(path), maxSkillUpload)
	case info.Mode().IsRegular() && filepath.Base(path) == "SKILL.md":
		return writePart("files", path, "SKILL.md", 1<<20)
	case info.IsDir():
		count := 0
		return filepath.WalkDir(path, func(filename string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			if !entry.Type().IsRegular() {
				return fmt.Errorf("skill contains a non-regular file %s", filename)
			}
			count++
			if count > 513 {
				return errors.New("skill upload exceeds its file count limit")
			}
			rel, err := filepath.Rel(path, filename)
			if err != nil {
				return err
			}
			return writePart("files", filename, filepath.ToSlash(rel), 1<<20)
		})
	default:
		return errors.New("expected a skill directory, SKILL.md, or ZIP archive")
	}
}
