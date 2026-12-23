package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/user1303836/wzyrm/internal/model"
	"github.com/user1303836/wzyrm/internal/themes"
)

var builtinThemeModes = map[string]bool{
	"light":    true,
	"dark":     true,
	"paper":    true,
	"mono":     true,
	"charcoal": true,
	"system":   true,
}

func cmdTheme(ctx context.Context, c *Client, args []string, jsonOut bool) error {
	return runThemeCommand(ctx, c, args, jsonOut, os.Stdout, os.Stdin)
}

func runThemeCommand(ctx context.Context, c *Client, args []string, jsonOut bool, out io.Writer, in io.Reader) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: wzyrm theme <ls|get|validate|install|apply|reset|rm>")
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "ls", "list":
		return cmdThemeLS(ctx, c, rest, jsonOut, out)
	case "get":
		return cmdThemeGet(ctx, c, rest, jsonOut, out)
	case "validate":
		return cmdThemeValidate(ctx, c, rest, jsonOut, out, in)
	case "install":
		return cmdThemeInstall(ctx, c, rest, jsonOut, out, in)
	case "apply":
		return cmdThemeApply(ctx, c, rest, jsonOut, out)
	case "reset":
		return cmdThemeReset(ctx, c, rest, jsonOut, out)
	case "rm", "delete":
		return cmdThemeRM(ctx, c, rest, jsonOut, out)
	default:
		return fmt.Errorf("unknown theme subcommand %q (expected ls|get|validate|install|apply|reset|rm)", sub)
	}
}

func writeIndentedJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func normalizeThemeSlugArg(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "custom:")
	s = strings.TrimSuffix(s, ".css")
	return s
}

func readThemeSource(pathArg string, in io.Reader) (raw []byte, inferredID string, err error) {
	const maxReadBytes = 4 << 20
	if pathArg == "-" {
		raw, err = io.ReadAll(io.LimitReader(in, maxReadBytes))
		return raw, "", err
	}
	f, err := os.Open(pathArg)
	if err != nil {
		return nil, "", err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, "", err
	}
	if st.IsDir() {
		return nil, "", fmt.Errorf("%s is a directory, not a CSS file", pathArg)
	}
	raw, err = io.ReadAll(io.LimitReader(f, maxReadBytes))
	if err != nil {
		return nil, "", err
	}
	base := filepath.Base(pathArg)
	inferredID = strings.TrimSuffix(base, ".css")
	return raw, inferredID, nil
}

func cmdThemeLS(ctx context.Context, c *Client, args []string, jsonOut bool, out io.Writer) error {
	fs := flag.NewFlagSet("theme ls", flag.ContinueOnError)
	jsonFlag := fs.Bool("json", jsonOut, "JSON output")
	if err := parseFlagsInterleaved(fs, args); err != nil {
		return err
	}

	var list []model.CustomTheme
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/themes", nil, &list); err != nil {
		return err
	}
	if list == nil {
		list = []model.CustomTheme{}
	}

	var active string
	var prefs map[string]any
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/prefs", nil, &prefs); err == nil {
		if v, ok := prefs["theme"].(string); ok {
			active = v
		}
	}

	if *jsonFlag {
		return writeIndentedJSON(out, map[string]any{
			"active": active,
			"themes": list,
		})
	}

	displayActive := active
	if displayActive == "" {
		displayActive = "light"
	}
	fmt.Fprintf(out, "active theme: %s\n", displayActive)
	if len(list) == 0 {
		fmt.Fprintln(out, "no custom themes installed")
		return nil
	}
	for _, th := range list {
		marker := " "
		if active == "custom:"+th.ID {
			marker = "*"
		}
		rev := th.Revision
		if rev == "" {
			rev = "-"
		}
		fmt.Fprintf(out, "%s %-22s  %-24s  [%-5s]  rev=%s  %dB\n", marker, th.ID, th.Name, th.Appearance, rev, th.SizeBytes)
	}
	return nil
}

func cmdThemeGet(ctx context.Context, c *Client, args []string, jsonOut bool, out io.Writer) error {
	fs := flag.NewFlagSet("theme get", flag.ContinueOnError)
	outPath := fs.String("out", "", "Write CSS to file path instead of stdout")
	jsonFlag := fs.Bool("json", jsonOut, "JSON output")
	if err := parseFlagsInterleaved(fs, args); err != nil {
		return err
	}
	if fs.NArg() == 0 {
		return fmt.Errorf("usage: wzyrm theme get <slug> [--out file.css] [--json]")
	}
	slug := normalizeThemeSlugArg(fs.Arg(0))
	if !themes.ValidSlug(slug) {
		return fmt.Errorf("invalid theme slug %q", fs.Arg(0))
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/api/v1/themes/"+url.PathEscape(slug)+".css", nil)
	if err != nil {
		return err
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	if c.Device != "" {
		req.Header.Set("X-Device-Name", c.Device)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, themes.MaxCSSBytes+1))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		var apiErr struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(raw, &apiErr) == nil && apiErr.Error != "" {
			return fmt.Errorf("HTTP %d: %s", resp.StatusCode, apiErr.Error)
		}
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}

	rev := strings.Trim(strings.TrimPrefix(strings.TrimSpace(resp.Header.Get("ETag")), "W/"), "\"")
	if rev == "" {
		rev = themes.ContentRevision(raw)
	}

	if *outPath != "" {
		if err := os.WriteFile(*outPath, raw, 0o644); err != nil {
			return err
		}
	}
	if *jsonFlag {
		payload := map[string]any{
			"id":         slug,
			"revision":   rev,
			"size_bytes": len(raw),
			"css":        string(raw),
		}
		if *outPath != "" {
			payload["out"] = *outPath
		}
		return writeIndentedJSON(out, payload)
	}
	if *outPath != "" {
		fmt.Fprintf(out, "wrote %s (%d bytes, rev=%s)\n", *outPath, len(raw), rev)
		return nil
	}
	_, err = out.Write(raw)
	return err
}

func cmdThemeValidate(ctx context.Context, c *Client, args []string, jsonOut bool, out io.Writer, in io.Reader) error {
	fs := flag.NewFlagSet("theme validate", flag.ContinueOnError)
	idFlag := fs.String("id", "", "Optional explicit theme slug")
	remote := fs.Bool("remote", false, "Validate via the hub API instead of local offline validator")
	jsonFlag := fs.Bool("json", jsonOut, "JSON output")
	if err := parseFlagsInterleaved(fs, args); err != nil {
		return err
	}
	if fs.NArg() == 0 {
		return fmt.Errorf("usage: wzyrm theme validate <file.css|-> [--id slug] [--remote] [--json]")
	}

	raw, inferredID, err := readThemeSource(fs.Arg(0), in)
	if err != nil {
		return err
	}
	id := strings.TrimSpace(*idFlag)
	if id == "" {
		id = inferredID
	}

	var res themes.ValidationResult
	if *remote {
		if err := c.doJSON(ctx, http.MethodPost, "/api/v1/themes/validate", map[string]any{
			"id":  id,
			"css": string(raw),
		}, &res); err != nil {
			return err
		}
	} else {
		res = themes.Validate(id, string(raw))
	}

	if *jsonFlag {
		if err := writeIndentedJSON(out, res); err != nil {
			return err
		}
	} else {
		status := "valid"
		if !res.Valid {
			status = "invalid"
		}
		fmt.Fprintf(out, "%s: slug=%q appearance=%s size=%dB rev=%s (%d errors, %d warnings)\n",
			status, res.Slug, res.Meta.Appearance, res.SizeBytes, res.Revision, len(res.Errors), len(res.Warnings))
		for _, d := range res.Errors {
			loc := ""
			if d.Line > 0 {
				loc = fmt.Sprintf("line %d", d.Line)
				if d.Column > 0 {
					loc += fmt.Sprintf(":%d", d.Column)
				}
				loc += " "
			}
			fmt.Fprintf(out, "  error   %s[%s] %s\n", loc, d.Code, d.Message)
		}
		for _, d := range res.Warnings {
			loc := ""
			if d.Line > 0 {
				loc = fmt.Sprintf("line %d", d.Line)
				if d.Column > 0 {
					loc += fmt.Sprintf(":%d", d.Column)
				}
				loc += " "
			}
			fmt.Fprintf(out, "  warning %s[%s] %s\n", loc, d.Code, d.Message)
		}
	}

	if !res.Valid {
		return fmt.Errorf("theme validation failed (%d error(s))", len(res.Errors))
	}
	return nil
}

func cmdThemeInstall(ctx context.Context, c *Client, args []string, jsonOut bool, out io.Writer, in io.Reader) error {
	fs := flag.NewFlagSet("theme install", flag.ContinueOnError)
	idFlag := fs.String("id", "", "Optional explicit theme slug")
	replace := fs.Bool("replace", false, "Allow replacing an existing theme with the same slug")
	ifRevision := fs.String("if-revision", "", "Only replace if the existing theme matches this revision")
	applyAfter := fs.Bool("apply", false, "Also apply the installed theme as the active hub theme")
	jsonFlag := fs.Bool("json", jsonOut, "JSON output")
	if err := parseFlagsInterleaved(fs, args); err != nil {
		return err
	}
	if fs.NArg() == 0 {
		return fmt.Errorf("usage: wzyrm theme install <file.css|-> [--id slug] [--replace] [--if-revision rev] [--apply] [--json]")
	}

	srcArg := fs.Arg(0)
	raw, inferredID, err := readThemeSource(srcArg, in)
	if err != nil {
		return err
	}
	id := strings.TrimSpace(*idFlag)
	if id == "" {
		id = inferredID
	}

	effectiveReplace := *replace || strings.TrimSpace(*ifRevision) != ""

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	if id != "" {
		_ = mw.WriteField("id", id)
	}
	_ = mw.WriteField("replace", strconv.FormatBool(effectiveReplace))
	if rev := strings.TrimSpace(*ifRevision); rev != "" {
		_ = mw.WriteField("if_revision", rev)
	}
	filename := "theme.css"
	if srcArg != "-" {
		filename = filepath.Base(srcArg)
	} else if id != "" {
		filename = id + ".css"
	}
	fw, err := mw.CreateFormFile("file", filename)
	if err != nil {
		return err
	}
	if _, err := fw.Write(raw); err != nil {
		return err
	}
	if err := mw.Close(); err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/api/v1/themes", &body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	if c.Device != "" {
		req.Header.Set("X-Device-Name", c.Device)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	respRaw, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusConflict {
		var conflict struct {
			Error    string             `json:"error"`
			Reason   string             `json:"reason"`
			Existing *model.CustomTheme `json:"existing"`
		}
		if json.Unmarshal(respRaw, &conflict) == nil {
			if conflict.Existing != nil && conflict.Existing.Revision != "" {
				return fmt.Errorf("HTTP 409: %s (existing slug=%s rev=%s; pass --replace or --if-revision %s)",
					conflict.Error, conflict.Existing.ID, conflict.Existing.Revision, conflict.Existing.Revision)
			}
			if conflict.Error != "" {
				return fmt.Errorf("HTTP 409: %s", conflict.Error)
			}
		}
		return fmt.Errorf("HTTP 409: %s", strings.TrimSpace(string(respRaw)))
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var apiErr struct {
			Error  string              `json:"error"`
			Errors []themes.Diagnostic `json:"errors"`
		}
		if json.Unmarshal(respRaw, &apiErr) == nil && apiErr.Error != "" {
			if len(apiErr.Errors) > 0 {
				return fmt.Errorf("HTTP %d: %s (%s)", resp.StatusCode, apiErr.Error, apiErr.Errors[0].Code)
			}
			return fmt.Errorf("HTTP %d: %s", resp.StatusCode, apiErr.Error)
		}
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respRaw)))
	}

	var saved model.CustomTheme
	if err := json.Unmarshal(respRaw, &saved); err != nil {
		return err
	}

	if *applyAfter {
		if err := c.doJSON(ctx, http.MethodPut, "/api/v1/prefs", map[string]any{
			"theme": "custom:" + saved.ID,
		}, nil); err != nil {
			return fmt.Errorf("installed %s, but failed to apply theme: %w", saved.ID, err)
		}
	}

	if *jsonFlag {
		if *applyAfter {
			return writeIndentedJSON(out, struct {
				model.CustomTheme
				Applied bool `json:"applied"`
			}{CustomTheme: saved, Applied: true})
		}
		return writeIndentedJSON(out, saved)
	}
	fmt.Fprintf(out, "installed %s (name=%q appearance=%s rev=%s %dB)\n",
		saved.ID, saved.Name, saved.Appearance, saved.Revision, saved.SizeBytes)
	if *applyAfter {
		fmt.Fprintf(out, "applied custom:%s\n", saved.ID)
	}
	return nil
}

func cmdThemeApply(ctx context.Context, c *Client, args []string, jsonOut bool, out io.Writer) error {
	fs := flag.NewFlagSet("theme apply", flag.ContinueOnError)
	jsonFlag := fs.Bool("json", jsonOut, "JSON output")
	if err := parseFlagsInterleaved(fs, args); err != nil {
		return err
	}
	if fs.NArg() == 0 {
		return fmt.Errorf("usage: wzyrm theme apply <light|dark|paper|mono|charcoal|system|custom:<slug>|<slug>> [--json]")
	}

	rawArg := strings.TrimSpace(fs.Arg(0))
	lower := strings.ToLower(rawArg)
	var target string
	if builtinThemeModes[lower] {
		target = lower
	} else {
		slug := normalizeThemeSlugArg(rawArg)
		if !themes.ValidSlug(slug) {
			return fmt.Errorf("invalid theme mode or slug %q", rawArg)
		}
		var list []model.CustomTheme
		if err := c.doJSON(ctx, http.MethodGet, "/api/v1/themes", nil, &list); err != nil {
			return err
		}
		found := false
		for _, th := range list {
			if th.ID == slug {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("custom theme %q is not installed on the hub", slug)
		}
		target = "custom:" + slug
	}

	var merged map[string]any
	if err := c.doJSON(ctx, http.MethodPut, "/api/v1/prefs", map[string]any{"theme": target}, &merged); err != nil {
		return err
	}
	if *jsonFlag {
		return writeIndentedJSON(out, map[string]any{
			"theme": target,
			"prefs": merged,
		})
	}
	fmt.Fprintf(out, "applied theme %s\n", target)
	return nil
}

func cmdThemeReset(ctx context.Context, c *Client, args []string, jsonOut bool, out io.Writer) error {
	fs := flag.NewFlagSet("theme reset", flag.ContinueOnError)
	jsonFlag := fs.Bool("json", jsonOut, "JSON output")
	if err := parseFlagsInterleaved(fs, args); err != nil {
		return err
	}

	var merged map[string]any
	if err := c.doJSON(ctx, http.MethodPut, "/api/v1/prefs", map[string]any{"theme": "light"}, &merged); err != nil {
		return err
	}
	if *jsonFlag {
		return writeIndentedJSON(out, map[string]any{
			"theme": "light",
			"prefs": merged,
		})
	}
	fmt.Fprintln(out, "reset theme to light")
	return nil
}

func cmdThemeRM(ctx context.Context, c *Client, args []string, jsonOut bool, out io.Writer) error {
	fs := flag.NewFlagSet("theme rm", flag.ContinueOnError)
	jsonFlag := fs.Bool("json", jsonOut, "JSON output")
	if err := parseFlagsInterleaved(fs, args); err != nil {
		return err
	}
	if fs.NArg() == 0 {
		return fmt.Errorf("usage: wzyrm theme rm <slug> [--json]")
	}
	slug := normalizeThemeSlugArg(fs.Arg(0))
	if !themes.ValidSlug(slug) {
		return fmt.Errorf("invalid theme slug %q", fs.Arg(0))
	}

	var wasActive bool
	var prefs map[string]any
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/prefs", nil, &prefs); err == nil {
		if active, _ := prefs["theme"].(string); active == "custom:"+slug {
			wasActive = true
		}
	}

	if err := c.doJSON(ctx, http.MethodDelete, "/api/v1/themes/"+url.PathEscape(slug), nil, nil); err != nil {
		return err
	}

	resetTo := ""
	if wasActive {
		if err := c.doJSON(ctx, http.MethodPut, "/api/v1/prefs", map[string]any{"theme": "light"}, nil); err != nil {
			return fmt.Errorf("removed theme %s, but failed to reset active theme to light: %w", slug, err)
		}
		resetTo = "light"
	}

	if *jsonFlag {
		payload := map[string]any{
			"ok": true,
			"id": slug,
		}
		if resetTo != "" {
			payload["reset_to"] = resetTo
		}
		return writeIndentedJSON(out, payload)
	}
	if resetTo != "" {
		fmt.Fprintf(out, "removed theme %s (reset active theme to %s)\n", slug, resetTo)
	} else {
		fmt.Fprintf(out, "removed theme %s\n", slug)
	}
	return nil
}
