package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"

	"github.com/google/uuid"
	"github.com/spf13/cobra"
)

func attachmentCommand(deps Deps) *cobra.Command {
	cmd := &cobra.Command{Use: "attachment", Short: "Access Baton attachments"}
	var output string
	download := &cobra.Command{
		Use:   "download <id> [--output <path>]",
		Short: "Download to standard output or a new file in the run's scratch directory",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := parseAttachmentID(args[0])
			if err != nil {
				return err
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			path, err := client.downloadAttachment(cmd.Context(), id, output, deps.Out)
			if err == nil && path != "" {
				_, err = fmt.Fprintln(cmd.OutOrStdout(), path)
			}
			return err
		},
	}
	download.Flags().StringVar(&output, "output", "", "Save to a new file and print its path")
	cmd.AddCommand(download)
	return cmd
}

func parseAttachmentID(raw string) (uuid.UUID, error) {
	id, err := uuid.Parse(raw)
	if err != nil || id == uuid.Nil {
		return uuid.Nil, usageError("attachment ID must be a UUID")
	}
	return id, nil
}

func (c *Client) downloadAttachment(ctx context.Context, id uuid.UUID, output string, stdout io.Writer) (string, error) {
	var dir, name string
	if output != "" {
		if c.runAuthenticated() {
			dir = loadRunEnv().get("BATON_ATTACHMENT_DIR")
			if !filepath.IsAbs(dir) {
				return "", usageError("the run has no attachment scratch directory")
			}
			if !filepath.IsLocal(output) || filepath.Clean(output) == "." {
				return "", usageError("run attachment output must be a relative file path inside the run scratch directory")
			}
			name = output
		} else {
			absolute, err := filepath.Abs(output)
			if err != nil {
				return "", fmt.Errorf("resolve attachment output path: %w", err)
			}
			dir, name = filepath.Split(absolute)
		}
	}

	err := c.request(ctx, http.MethodGet, "/api/attachments/"+id.String()+"?download=1", nil, "", func(resp *http.Response) error {
		if output == "" {
			if _, err := io.Copy(stdout, resp.Body); err != nil {
				return fmt.Errorf("stream attachment: %w", err)
			}
			return nil
		}
		root, err := os.OpenRoot(dir)
		if err != nil {
			return fmt.Errorf("open attachment output directory: %w", err)
		}
		defer root.Close()
		if c.runAuthenticated() {
			if err := root.MkdirAll(filepath.Dir(name), 0700); err != nil {
				return fmt.Errorf("create attachment output directory: %w", err)
			}
		}
		file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return fmt.Errorf("create attachment output file: %w", err)
		}
		info, statErr := file.Stat()
		_, copyErr := io.Copy(file, resp.Body)
		if err := errors.Join(copyErr, file.Close()); err != nil {
			if current, checkErr := root.Lstat(name); statErr == nil && checkErr == nil && os.SameFile(info, current) {
				err = errors.Join(err, root.Remove(name))
			}
			return fmt.Errorf("save attachment: %w", err)
		}
		return nil
	})
	if output == "" || err != nil {
		return "", err
	}
	return filepath.Join(dir, name), nil
}

func (s *mcpStdioServer) callDownloadAttachment(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		AttachmentID string `json:"attachment_id"`
		Output       string `json:"output"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	id, err := parseAttachmentID(args.AttachmentID)
	if err != nil {
		return toolErrorResult(err)
	}
	client, _, err := s.resolveWorkspaceClient(ctx, "")
	if err != nil {
		return toolErrorResult(err)
	}
	if args.Output == "" {
		args.Output = id.String()
	}
	path, err := client.downloadAttachment(ctx, id, args.Output, nil)
	if err != nil {
		return toolErrorResult(err)
	}
	return toolSuccessResult(map[string]string{"path": path})
}
