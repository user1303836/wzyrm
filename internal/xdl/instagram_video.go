package xdl

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"tailscale.com/net/socks5"
)

// yt-dlp follows its own redirects. Resolve each HTTPS destination through
// the same checked dialer as the Go downloader, including after redirects.
func instagramDial(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	host = strings.ToLower(host)
	if err != nil || network != "tcp" || port != "443" || !(host == "instagram.com" ||
		strings.HasSuffix(host, ".instagram.com") || strings.HasSuffix(host, ".cdninstagram.com") || strings.HasSuffix(host, ".fbcdn.net")) {
		return nil, errBlockedURL
	}
	return safeDialContext(ctx, network, addr)
}

type instagramListener struct {
	net.Listener
	ctx context.Context
}

func (ln instagramListener) Accept() (net.Conn, error) {
	c, err := ln.Listener.Accept()
	if err == nil {
		context.AfterFunc(ln.ctx, func() { c.Close() })
	}
	return c, err
}

func (w *Worker) runInstagramVideos(ctx context.Context, bin string, link MediaLink, dir string, maxBytes int64, indexes []string) error {
	ctx, cancel := context.WithTimeout(ctx, w.ytdlpTimeout)
	defer cancel()
	if w.runYtdlp != nil {
		return w.runYtdlp(ctx, bin, link.CanonicalURL, dir)
	}
	args := []string{"--ignore-config", "--no-plugin-dirs", "--no-cache-dir", "--downloader", "native"}
	if len(indexes) != 0 {
		// Recent yt-dlp returns a no-formats error for each photo in a playlist.
		args = append(args, "--playlist-items", strings.Join(indexes, ","))
	} else {
		args = append(args, "--playlist-end", strconv.Itoa(instagramMaxSlides))
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer ln.Close()
	server := socks5.Server{Username: "wzyrm", Password: rand.Text(), Dialer: instagramDial, Logf: func(string, ...any) {}}
	go server.Serve(instagramListener{ln, ctx})
	args = append(args, "--proxy", "socks5h://wzyrm:"+server.Password+"@"+ln.Addr().String())
	return w.execYtdlpForPlatform(ctx, bin, link, dir, maxBytes, args...)
}

func instagramVideoExt(path string, maxBytes int64) (string, error) {
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() == 0 {
		return "", errInvalidFile
	}
	if st.Size() > maxBytes {
		return "", errDownloadLimit
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	head, err := io.ReadAll(io.LimitReader(f, 512))
	if err != nil {
		return "", err
	}
	ext := sniffFile(head, "", "")
	if !strings.HasPrefix(fileTypes[ext], "video/") {
		return "", errInvalidFile
	}
	return ext, nil
}

// A mixed playlist can leave complete video files even when yt-dlp exits
// nonzero. Match child IDs first, then original numeric playlist positions.
func (p *instagramPost) collectVideos(dir string, maxBytes int64) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	unknown := p.Expected == 0
	var names []string
	var outputErr error
	for _, entry := range entries {
		name := entry.Name()
		ext := filepath.Ext(name)
		if strings.HasSuffix(name, ".info.json") {
			if st, err := entry.Info(); err == nil && st.Mode().IsRegular() && st.Size() <= 8<<20 {
				names = append(names, name)
			}
			continue
		}
		if !strings.HasPrefix(fileTypes[ext], "video/") || isIgnoredYtdlpFile(name) {
			continue
		}
		base := strings.TrimSuffix(name, ext)
		if strings.Contains(base, ".") {
			continue
		}
		index := 1
		code := base
		if i := strings.LastIndexByte(base, '_'); i >= 0 {
			code = base[:i]
			index, _ = strconv.Atoi(base[i+1:])
		}
		if index < 1 || index > instagramMaxSlides {
			continue
		}
		path := filepath.Join(dir, name)
		suffix, err := instagramVideoExt(path, maxBytes)
		if err != nil {
			outputErr = err
			continue
		}
		if unknown {
			for len(p.Slides) < index {
				p.Slides = append(p.Slides, instagramSlide{Video: true})
			}
			p.Expected = len(p.Slides)
		} else if i := slices.IndexFunc(p.Slides, func(s instagramSlide) bool { return s.Video && s.Code != "" && s.Code == code }); i >= 0 {
			index = i + 1
		} else if index > len(p.Slides) || !p.Slides[index-1].Video {
			continue
		}
		s := &p.Slides[index-1]
		s.Path, s.Ext = path, suffix
	}
	if info := readYtdlpInfoJSON(dir, names); info != nil {
		if unknown {
			p.Expected = max(p.Expected, info.PlaylistCount, info.Entries)
		}
		p.Username = first(p.Username, info.Channel)
		if !digitsOnlyRe.MatchString(info.UploaderID) {
			p.Username = first(p.Username, info.UploaderID)
		}
		p.Name = first(p.Name, info.Uploader)
		p.Caption = first(p.Caption, info.Description)
		if p.Username == "" && p.Name == "" {
			p.Title = first(p.Title, info.Title)
		}
	}
	return outputErr
}

func instagramVideoError(err error) error {
	if isYtdlpSizeLimitError(err) {
		return errDownloadLimit
	}
	if errors.Is(err, errMediaToolsSetupFailed) || errors.Is(err, errYtdlpRequired) {
		return err
	}
	return errors.New("Instagram didn’t provide a playable video. It may require sign-in.")
}
