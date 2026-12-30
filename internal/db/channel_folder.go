package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/user1303836/wzyrm/internal/storage"
)

var ErrAlreadyLinked = errors.New("file already linked in this channel")

func (d *DB) HasChannelFolders(ctx context.Context) (bool, error) {
	var any bool
	err := d.sql.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM channel_local_folders)").Scan(&any)
	return any, err
}

func folderForChannel(ctx context.Context, q sqlQueryer, id string) (storage.ChannelFolder, error) {
	var f storage.ChannelFolder
	err := q.QueryRowContext(ctx, "SELECT path, identity FROM channel_local_folders WHERE channel_id=?", id).Scan(&f.Path, &f.Identity)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return f, err
}

// Folder management must not follow an old ID or slug into a merged channel.
func (d *DB) ChannelFolder(ctx context.Context, idOrSlug string) (string, storage.ChannelFolder, error) {
	var id, kind, slug string
	var folder storage.ChannelFolder
	key := strings.TrimPrefix(strings.TrimSpace(idOrSlug), "#")
	err := d.sql.QueryRowContext(ctx, `
		SELECT c.id, c.kind, c.slug, COALESCE(f.path, ''), COALESCE(f.identity, '')
		FROM channels c LEFT JOIN channel_local_folders f ON c.id=f.channel_id
		WHERE c.id=? OR c.slug=?`, key, strings.ToLower(key)).Scan(&id, &kind, &slug, &folder.Path, &folder.Identity)
	if errors.Is(err, sql.ErrNoRows) {
		return "", folder, ErrNotFound
	}
	if kind == "scratchpad" || slug == "_" {
		return "", folder, fmt.Errorf("%w: Scratchpad cannot use a local folder.", ErrInvalidInput)
	}
	return id, folder, err
}

func setChannelFolder(ctx context.Context, tx *sql.Tx, id string, folder storage.ChannelFolder) error {
	scopes, err := tokenScopesForTx(ctx, tx, "", nil)
	if err != nil {
		return err
	}
	if scopes != nil && !TokenHasScope(scopes, "*") {
		return ErrForbidden
	}
	if folder.Path == "" {
		_, err = tx.ExecContext(ctx, "DELETE FROM channel_local_folders WHERE channel_id=?", id)
	} else {
		_, err = tx.ExecContext(ctx, `INSERT INTO channel_local_folders(channel_id,path,identity) VALUES(?,?,?)
			ON CONFLICT(channel_id) DO UPDATE SET path=excluded.path, identity=excluded.identity`, id, folder.Path, folder.Identity)
	}
	return err
}

// Resolve routing before streaming. Recheck the actual destination under the writer lock.
func (d *DB) UploadFolder(ctx context.Context, in CreateItemInput) (storage.ChannelFolder, error) {
	var empty storage.ChannelFolder
	if any, err := d.HasChannelFolders(ctx); err != nil || !any {
		return empty, err
	}
	tx, err := d.sql.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return empty, err
	}
	defer tx.Rollback()
	id, slug, _, _, err := resolveChannelByIDQ(ctx, tx, in.ChannelID)
	if err != nil {
		return empty, err
	}
	if err := checkChannelWriteTx(ctx, tx, in.Scopes, id); err != nil {
		return empty, err
	}
	routed, _, _ := d.evaluateRoutingRulesTx(ctx, tx, slug, in, ExtractURLs(in.Body))
	if target := routedChannelID(ctx, tx, id, slug, routed, in.ThreadID); target != id {
		if err := checkChannelWriteTx(ctx, tx, in.Scopes, target); err != nil {
			return empty, err
		}
		id = target
	}
	return folderForChannel(ctx, tx, id)
}

func routedChannelID(ctx context.Context, tx *sql.Tx, id, slug, routed string, thread *string) string {
	if routed != "" && !strings.EqualFold(routed, slug) && (thread == nil || *thread == "") {
		if target, _, _, err := resolveChannelQ(ctx, tx, routed); err == nil {
			return target
		}
	}
	return id
}

func (a *CreateAttachmentInput) finishUpload(ctx context.Context, tx *sql.Tx, channelID string) error {
	if a.UploadFolder != nil {
		actual, err := folderForChannel(ctx, tx, channelID)
		if err != nil {
			return err
		}
		if actual != *a.UploadFolder {
			return fmt.Errorf("%w: The channel folder changed. Try saving again.", ErrConflict)
		}
	}
	if a.StagedFile != nil {
		// Missing originals still belong to their posts, including other channels and Trash.
		path, err := a.StagedFile.Publish(ctx, a.Filename, func(path string, caseInsensitive bool) (bool, error) {
			match := "linked_path=?"
			if caseInsensitive {
				match = "wzyrm_lower(linked_path)=wzyrm_lower(?)"
			}
			var reserved bool
			err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM attachments
				WHERE storage_mode='linked' AND `+match+`)`, path).Scan(&reserved)
			return reserved, err
		})
		if err != nil {
			return err
		}
		a.Filename, a.LinkedPath = filepath.Base(path), path
	}
	return a.markUploadAttached(ctx, tx)
}

// Include Trash so a rescan cannot silently resurrect a deleted post.
func hasLinkedPath(ctx context.Context, q sqlQueryer, channelID, path string) (bool, error) {
	var found bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM attachments a JOIN items i ON i.id=a.item_id
		WHERE a.storage_mode='linked' AND a.linked_path=? AND i.channel_id=?)`, path, channelID).Scan(&found)
	return found, err
}

func (d *DB) HasLinkedPath(ctx context.Context, channelID, path string) (bool, error) {
	return hasLinkedPath(ctx, d.sql, channelID, path)
}

func (d *DB) AttachmentFolder(ctx context.Context, itemID string, scopes []string) (storage.ChannelFolder, error) {
	tx, err := d.sql.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return storage.ChannelFolder{}, err
	}
	defer tx.Rollback()
	var channelID string
	err = tx.QueryRowContext(ctx, "SELECT channel_id FROM items WHERE id=? AND deleted_at IS NULL", itemID).Scan(&channelID)
	if errors.Is(err, sql.ErrNoRows) {
		return storage.ChannelFolder{}, ErrNotFound
	}
	if err != nil {
		return storage.ChannelFolder{}, err
	}
	if err := checkChannelWriteTx(ctx, tx, scopes, channelID); err != nil {
		return storage.ChannelFolder{}, err
	}
	return folderForChannel(ctx, tx, channelID)
}
