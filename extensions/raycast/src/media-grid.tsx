import { Action, ActionPanel, Detail, Grid, Icon, Toast, open, openExtensionPreferences, showToast } from "@raycast/api";
import { spawn } from "node:child_process";
import fs from "node:fs";
import { useEffect, useMemo, useState } from "react";
import {
  Attachment,
  Channel,
  Item,
  authenticatedAssetUrl,
  downloadAttachmentToTemp,
  formatBytes,
  formatRelativeDate,
  getDownloadUrl,
  getWzyrmChannelUrl,
  listChannels,
  listGlobalMedia,
  resolveAssetUrl,
} from "./lib/api";

interface MediaTile {
  attachment: Attachment;
  item: Item;
}

function mediaSubtitle(tile: MediaTile): string {
  const ch = `#${tile.item.channel_slug || "_"}`;
  const { width, height, kind } = tile.attachment;
  if (kind === "video") return `${ch} · Video`;
  if (width && height) return `${ch} · ${width}×${height}`;
  return `${ch} · ${formatRelativeDate(tile.item.created_at)}`;
}

async function openQuickLook(att: Attachment) {
  const toast = await showToast({ style: Toast.Style.Animated, title: `Loading ${att.filename}…` });
  try {
    const localPath =
      att.storage_mode === "linked" && att.linked_path && fs.existsSync(att.linked_path)
        ? att.linked_path
        : await downloadAttachmentToTemp(att);
    const child = spawn("qlmanage", ["-p", localPath], { detached: true, stdio: "ignore" });
    child.unref();
    toast.hide();
  } catch (err) {
    toast.style = Toast.Style.Failure;
    toast.title = "Quick Look failed";
    toast.message = err instanceof Error ? err.message : String(err);
  }
}

async function openLocally(att: Attachment) {
  const toast = await showToast({ style: Toast.Style.Animated, title: `Opening ${att.filename}…` });
  try {
    const localPath = await downloadAttachmentToTemp(att);
    await open(localPath);
    toast.style = Toast.Style.Success;
    toast.title = `Opened ${att.filename}`;
  } catch (err) {
    toast.style = Toast.Style.Failure;
    toast.title = "Open failed";
    toast.message = err instanceof Error ? err.message : String(err);
  }
}

function MediaDetail({ tile }: { tile: MediaTile }) {
  const { attachment: att, item } = tile;
  const previewUrl = authenticatedAssetUrl(att.kind === "image" ? att.content_url : att.thumb_url || att.content_url);
  const contentUrl = resolveAssetUrl(att.content_url);

  const mdParts = [`![${att.filename}](${previewUrl})`];
  if (item.body.trim()) mdParts.push(item.body.trim());
  if (att.extracted_text?.trim()) mdParts.push(`### Extracted Text\n\n${att.extracted_text.trim()}`);

  return (
    <Detail
      navigationTitle={att.filename}
      markdown={mdParts.join("\n\n")}
      metadata={
        <Detail.Metadata>
          <Detail.Metadata.Label title="Filename" text={att.filename} />
          <Detail.Metadata.Label title="Channel" text={`#${item.channel_slug || "_"}`} />
          <Detail.Metadata.Label title="Type" text={`${att.kind} (${att.mime_type})`} />
          <Detail.Metadata.Label title="Size" text={formatBytes(att.size_bytes)} />
          {att.width && att.height ? (
            <Detail.Metadata.Label title="Dimensions" text={`${att.width} × ${att.height}`} />
          ) : null}
          <Detail.Metadata.Label title="Saved" text={new Date(item.created_at).toLocaleString()} />
        </Detail.Metadata>
      }
      actions={
        <ActionPanel>
          <Action title="Open in macOS Quick Look" icon={Icon.Eye} onAction={() => openQuickLook(att)} />
          <Action
            title="Download & Open Locally"
            icon={Icon.Download}
            shortcut={{ modifiers: ["cmd"], key: "e" }}
            onAction={() => openLocally(att)}
          />
          <Action.OpenInBrowser title="Open in Browser" url={authenticatedAssetUrl(att.content_url)} shortcut={{ modifiers: ["cmd"], key: "o" }} />
          <Action.CopyToClipboard
            title="Copy Media URL"
            content={contentUrl}
            shortcut={{ modifiers: ["cmd", "shift"], key: "c" }}
          />
          {att.extracted_text?.trim() ? (
            <Action.CopyToClipboard title="Copy OCR Text" content={att.extracted_text.trim()} icon={Icon.TextCursor} />
          ) : null}
          <Action.OpenInBrowser
            title="Open Channel in wzyrm"
            url={getWzyrmChannelUrl(item.channel_slug)}
            icon={Icon.Globe}
          />
        </ActionPanel>
      }
    />
  );
}

export default function MediaGridCommand() {
  const [channelSlug, setChannelSlug] = useState("all");
  const [channels, setChannels] = useState<Channel[]>([]);
  const [items, setItems] = useState<Item[]>([]);
  const [error, setError] = useState<string | null>(null);
  const [isLoading, setIsLoading] = useState(true);
  const [reloadNonce, setReloadNonce] = useState(0);

  useEffect(() => {
    const controller = new AbortController();
    listChannels(controller.signal)
      .then(setChannels)
      .catch(() => {});
    return () => controller.abort();
  }, [reloadNonce]);

  useEffect(() => {
    const controller = new AbortController();
    setIsLoading(true);
    listGlobalMedia({ channelSlug, limit: 100, signal: controller.signal })
      .then((res) => {
        if (controller.signal.aborted) return;
        setError(null);
        setItems(res);
      })
      .catch(async (err) => {
        if (controller.signal.aborted) return;
        const message = err instanceof Error ? err.message : String(err);
        setItems([]);
        setError(message);
        await showToast({
          style: Toast.Style.Failure,
          title: "Failed to load media",
          message,
          primaryAction: {
            title: "Open Extension Preferences",
            onAction: () => openExtensionPreferences(),
          },
        });
      })
      .finally(() => {
        if (!controller.signal.aborted) setIsLoading(false);
      });
    return () => controller.abort();
  }, [channelSlug, reloadNonce]);

  const tiles = useMemo<MediaTile[]>(() => {
    const out: MediaTile[] = [];
    for (const item of items) {
      for (const att of item.attachments ?? []) {
        if (att.kind === "image" || att.kind === "video") {
          out.push({ attachment: att, item });
        }
      }
    }
    return out;
  }, [items]);

  return (
    <Grid
      columns={4}
      aspectRatio="4/3"
      fit={Grid.Fit.Fill}
      filtering
      isLoading={isLoading}
      searchBarPlaceholder="Filter images & videos by filename, channel, tags, or OCR text…"
      searchBarAccessory={
        <Grid.Dropdown tooltip="Filter by Channel" value={channelSlug} onChange={setChannelSlug}>
          <Grid.Dropdown.Item title="All Channels" value="all" icon={Icon.AppWindowGrid3x3} />
          <Grid.Dropdown.Section title="Channels">
            {channels.map((ch) => (
              <Grid.Dropdown.Item key={ch.id} title={`#${ch.slug}`} value={ch.slug} icon={Icon.Hashtag} />
            ))}
          </Grid.Dropdown.Section>
        </Grid.Dropdown>
      }
    >
      {error && !isLoading ? (
        <Grid.EmptyView
          icon={Icon.ExclamationMark}
          title="Unable to reach wzyrm hub"
          description={error}
          actions={
            <ActionPanel>
              <Action
                title="Retry"
                icon={Icon.ArrowClockwise}
                onAction={() => setReloadNonce((n) => n + 1)}
              />
              <Action
                title="Open Extension Preferences"
                icon={Icon.Gear}
                onAction={() => openExtensionPreferences()}
              />
            </ActionPanel>
          }
        />
      ) : tiles.length === 0 && !isLoading ? (
        <Grid.EmptyView
          icon={Icon.Image}
          title="No media found"
          description={channelSlug === "all" ? "Drop images or videos into any wzyrm channel." : `No media in #${channelSlug}.`}
          actions={
            <ActionPanel>
              <Action
                title="Refresh"
                icon={Icon.ArrowClockwise}
                onAction={() => setReloadNonce((n) => n + 1)}
              />
              <Action
                title="Open Extension Preferences"
                icon={Icon.Gear}
                onAction={() => openExtensionPreferences()}
              />
            </ActionPanel>
          }
        />
      ) : (
        tiles.map((tile) => {
          const { attachment: att, item } = tile;
          const thumbUrl = authenticatedAssetUrl(att.thumb_url || att.content_url);
          const contentUrl = resolveAssetUrl(att.content_url);
          const hasLocalFile =
            att.storage_mode === "linked" && Boolean(att.linked_path) && fs.existsSync(att.linked_path!);

          const keywords = [
            att.filename,
            item.channel_slug || "",
            item.body,
            att.extracted_text || "",
            ...(item.tags?.map((t) => t.name) ?? []),
          ].filter(Boolean);

          return (
            <Grid.Item
              key={att.id}
              content={{
                source: thumbUrl,
                fallback: att.kind === "video" ? Icon.Video : Icon.Image,
              }}
              title={att.filename}
              subtitle={mediaSubtitle(tile)}
              keywords={keywords}
              quickLook={hasLocalFile ? { path: att.linked_path!, name: att.filename } : undefined}
              actions={
                <ActionPanel>
                  <ActionPanel.Section>
                    <Action.Push title="Quick Look" icon={Icon.Eye} target={<MediaDetail tile={tile} />} />
                    {hasLocalFile ? (
                      <Action.ToggleQuickLook shortcut={{ modifiers: ["cmd"], key: "y" }} />
                    ) : (
                      <Action
                        title="Preview in macOS Quick Look"
                        icon={Icon.Eye}
                        shortcut={{ modifiers: ["cmd"], key: "y" }}
                        onAction={() => openQuickLook(att)}
                      />
                    )}
                    <Action.OpenInBrowser
                      title="Open in Browser"
                      url={authenticatedAssetUrl(att.content_url)}
                      shortcut={{ modifiers: ["cmd"], key: "o" }}
                    />
                    <Action.CopyToClipboard
                      title="Copy Media URL"
                      content={contentUrl}
                      shortcut={{ modifiers: ["cmd", "shift"], key: "c" }}
                    />
                  </ActionPanel.Section>

                  <ActionPanel.Section>
                    <Action
                      title="Download & Open Locally"
                      icon={Icon.Download}
                      shortcut={{ modifiers: ["cmd"], key: "e" }}
                      onAction={() => openLocally(att)}
                    />
                    <Action.OpenInBrowser title="Download in Browser" url={getDownloadUrl(att.content_url)} />
                    {att.extracted_text?.trim() ? (
                      <Action.CopyToClipboard
                        title="Copy Extracted OCR Text"
                        content={att.extracted_text.trim()}
                        icon={Icon.TextCursor}
                      />
                    ) : null}
                    <Action.OpenInBrowser
                      title="Open Channel in wzyrm"
                      url={getWzyrmChannelUrl(item.channel_slug)}
                      icon={Icon.Globe}
                    />
                    <Action
                      title="Refresh"
                      icon={Icon.ArrowClockwise}
                      shortcut={{ modifiers: ["cmd"], key: "r" }}
                      onAction={() => setReloadNonce((n) => n + 1)}
                    />
                    <Action
                      title="Open Extension Preferences"
                      icon={Icon.Gear}
                      onAction={() => openExtensionPreferences()}
                    />
                  </ActionPanel.Section>
                </ActionPanel>
              }
            />
          );
        })
      )}
    </Grid>
  );
}
