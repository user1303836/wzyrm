import { Action, ActionPanel, Color, Icon, List, Toast, open, openExtensionPreferences, showToast } from "@raycast/api";
import { useEffect, useState } from "react";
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
  listRecentItems,
  resolveAssetUrl,
  searchItems,
} from "./lib/api";

function primaryLink(item: Item) {
  return item.links && item.links.length > 0 ? item.links[0] : undefined;
}

function primaryAttachment(item: Item): Attachment | undefined {
  return item.attachments && item.attachments.length > 0 ? item.attachments[0] : undefined;
}

function itemTypeLabel(item: Item): string {
  const att = primaryAttachment(item);
  if (att) {
    switch (att.kind) {
      case "image":
        return "Image";
      case "video":
        return "Video";
      case "audio":
        return "Audio";
      case "document":
        return "Doc";
      default:
        return "File";
    }
  }
  if (primaryLink(item)) return "Link";
  return "Note";
}

function itemIcon(item: Item): List.Item.Props["icon"] {
  const att = primaryAttachment(item);
  if (att?.kind === "image" && (att.thumb_url || att.content_url)) {
    return {
      source: authenticatedAssetUrl(att.thumb_url || att.content_url),
      fallback: Icon.Image,
    };
  }
  if (att) {
    switch (att.kind) {
      case "video":
        return Icon.Video;
      case "audio":
        return Icon.Music;
      case "document":
        return Icon.Document;
      default:
        return Icon.Paperclip;
    }
  }
  const link = primaryLink(item);
  if (link) {
    return link.favicon_url
      ? { source: authenticatedAssetUrl(link.favicon_url), fallback: Icon.Link }
      : Icon.Link;
  }
  return Icon.Text;
}

function itemTitle(item: Item): string {
  const link = primaryLink(item);
  const att = primaryAttachment(item);
  const firstLine = item.body.trim().split("\n")[0]?.trim();
  if (link?.title) return link.title;
  if (firstLine) return firstLine.length > 96 ? `${firstLine.slice(0, 95)}…` : firstLine;
  if (att?.filename) return att.filename;
  if (link?.url) return link.url;
  return "(empty item)";
}

function itemSubtitle(item: Item): string | undefined {
  const link = primaryLink(item);
  const att = primaryAttachment(item);
  if (link) return link.domain;
  if (att) {
    const extra = item.attachments && item.attachments.length > 1 ? ` +${item.attachments.length - 1}` : "";
    return `${att.filename} (${formatBytes(att.size_bytes)})${extra}`;
  }
  const ocr = item.attachments?.find((a) => a.extracted_text)?.extracted_text;
  if (ocr) return ocr.replace(/\s+/g, " ").slice(0, 72);
  return undefined;
}

function buildDetailMarkdown(item: Item): string {
  const sections: string[] = [];
  const att = primaryAttachment(item);
  const link = primaryLink(item);

  if (att && (att.kind === "image" || att.kind === "video") && (att.thumb_url || att.content_url)) {
    sections.push(`![${att.filename}](${authenticatedAssetUrl(att.thumb_url || att.content_url)})`);
  } else if (link?.image_url) {
    sections.push(`![${link.title || link.domain}](${authenticatedAssetUrl(link.image_url)})`);
  }

  if (item.body.trim()) {
    sections.push(item.body.trim());
  }

  if (link?.description) {
    sections.push(`> ${link.description}`);
  }

  const ocrTexts = (item.attachments ?? [])
    .map((a) => a.extracted_text?.trim())
    .filter((t): t is string => Boolean(t));
  if (ocrTexts.length > 0) {
    sections.push(`### Extracted Text\n\n${ocrTexts.join("\n\n")}`);
  }

  return sections.join("\n\n") || "_No text preview available._";
}

export default function SearchWzyrmCommand() {
  const [query, setQuery] = useState("");
  const [channelSlug, setChannelSlug] = useState("all");
  const [channels, setChannels] = useState<Channel[]>([]);
  const [items, setItems] = useState<Item[]>([]);
  const [error, setError] = useState<string | null>(null);
  const [isLoading, setIsLoading] = useState(true);
  const [showingDetail, setShowingDetail] = useState(false);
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
    const trimmed = query.trim();
    const effectiveQuery =
      channelSlug !== "all" && !/\b(?:in|channel):/i.test(trimmed)
        ? `in:#${channelSlug}${trimmed ? ` ${trimmed}` : ""}`
        : trimmed;

    const timer = setTimeout(async () => {
      setIsLoading(true);
      try {
        const res = effectiveQuery
          ? await searchItems(effectiveQuery, 60, controller.signal)
          : await listRecentItems(40, controller.signal);
        if (controller.signal.aborted) return;
        setError(null);
        setItems(res);
      } catch (err) {
        if (controller.signal.aborted) return;
        const message = err instanceof Error ? err.message : String(err);
        setItems([]);
        setError(message);
        await showToast({
          style: Toast.Style.Failure,
          title: "Failed to reach wzyrm hub",
          message,
          primaryAction: {
            title: "Open Extension Preferences",
            onAction: () => openExtensionPreferences(),
          },
        });
      } finally {
        if (!controller.signal.aborted) setIsLoading(false);
      }
    }, trimmed ? 150 : 0);

    return () => {
      clearTimeout(timer);
      controller.abort();
    };
  }, [query, channelSlug, reloadNonce]);

  async function handleDownloadAndOpen(att: Attachment) {
    const toast = await showToast({ style: Toast.Style.Animated, title: `Opening ${att.filename}…` });
    try {
      const localPath = await downloadAttachmentToTemp(att);
      await open(localPath);
      toast.style = Toast.Style.Success;
      toast.title = `Opened ${att.filename}`;
    } catch (err) {
      toast.style = Toast.Style.Failure;
      toast.title = "Download failed";
      toast.message = err instanceof Error ? err.message : String(err);
    }
  }

  return (
    <List
      isLoading={isLoading}
      isShowingDetail={showingDetail}
      onSearchTextChange={setQuery}
      searchBarPlaceholder="Search notes, links, files, OCR text (supports type:, in:#channel, #tag)…"
      throttle
      searchBarAccessory={
        <List.Dropdown tooltip="Filter by Channel" value={channelSlug} onChange={setChannelSlug}>
          <List.Dropdown.Item title="All Channels" value="all" icon={Icon.Tray} />
          <List.Dropdown.Section title="Channels">
            {channels.map((ch) => (
              <List.Dropdown.Item key={ch.id} title={`#${ch.slug}`} value={ch.slug} icon={Icon.Hashtag} />
            ))}
          </List.Dropdown.Section>
        </List.Dropdown>
      }
    >
      {error && !isLoading ? (
        <List.EmptyView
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
      ) : items.length === 0 && !isLoading ? (
        <List.EmptyView
          icon={Icon.MagnifyingGlass}
          title={query.trim() ? "No matching items" : "No items yet"}
          description={
            query.trim()
              ? "Try another keyword or qualifier (type:image, type:link, in:#_, #tag)."
              : "Drop notes, links, or media into wzyrm to search them here."
          }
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
        items.map((item) => {
          const link = primaryLink(item);
          const att = primaryAttachment(item);
          const typeLabel = itemTypeLabel(item);
          const copyText = item.body.trim() || link?.url || (att ? resolveAssetUrl(att.content_url) : "");
          const ocrText = (item.attachments ?? [])
            .map((a) => a.extracted_text?.trim())
            .filter(Boolean)
            .join("\n\n");

          const accessories: List.Item.Accessory[] = [];
          if (!showingDetail) {
            if (item.pinned) {
              accessories.push({ icon: { source: Icon.Pin, tintColor: Color.Orange }, tooltip: "Pinned" });
            }
            accessories.push({ tag: `#${item.channel_slug || "_"}` });
            accessories.push({ tag: { value: typeLabel, color: Color.SecondaryText } });
            accessories.push({ text: formatRelativeDate(item.created_at) });
          }

          return (
            <List.Item
              key={item.id}
              icon={itemIcon(item)}
              title={itemTitle(item)}
              subtitle={showingDetail ? undefined : itemSubtitle(item)}
              accessories={accessories}
              detail={
                <List.Item.Detail
                  markdown={buildDetailMarkdown(item)}
                  metadata={
                    <List.Item.Detail.Metadata>
                      <List.Item.Detail.Metadata.Label title="Channel" text={`#${item.channel_slug || "_"}`} />
                      <List.Item.Detail.Metadata.Label title="Type" text={typeLabel} />
                      <List.Item.Detail.Metadata.Label
                        title="Saved"
                        text={new Date(item.created_at).toLocaleString()}
                      />
                      {link ? (
                        <List.Item.Detail.Metadata.Link title="Link" target={link.url} text={link.domain} />
                      ) : null}
                      {att ? (
                        <List.Item.Detail.Metadata.Label
                          title="Attachment"
                          text={`${att.filename} (${formatBytes(att.size_bytes)})`}
                        />
                      ) : null}
                      {item.tags && item.tags.length > 0 ? (
                        <List.Item.Detail.Metadata.TagList title="Tags">
                          {item.tags.map((t) => (
                            <List.Item.Detail.Metadata.TagList.Item key={t.id} text={`#${t.name}`} />
                          ))}
                        </List.Item.Detail.Metadata.TagList>
                      ) : null}
                    </List.Item.Detail.Metadata>
                  }
                />
              }
              actions={
                <ActionPanel>
                  <ActionPanel.Section>
                    {copyText ? (
                      <Action.CopyToClipboard
                        title={item.body.trim() ? "Copy Body" : "Copy URL"}
                        content={copyText}
                      />
                    ) : null}
                    {link ? (
                      <Action.OpenInBrowser
                        title="Open Link"
                        url={link.url}
                        shortcut={{ modifiers: ["cmd"], key: "o" }}
                      />
                    ) : null}
                    <Action.OpenInBrowser
                      title="Open in wzyrm"
                      url={getWzyrmChannelUrl(item.channel_slug)}
                      icon={Icon.Globe}
                      shortcut={{ modifiers: ["cmd", "shift"], key: "o" }}
                    />
                    {att ? (
                      <Action
                        title="Download & Open Attachment"
                        icon={Icon.Download}
                        shortcut={{ modifiers: ["cmd"], key: "e" }}
                        onAction={() => handleDownloadAndOpen(att)}
                      />
                    ) : null}
                  </ActionPanel.Section>

                  <ActionPanel.Section>
                    {link ? (
                      <Action.CopyToClipboard
                        title="Copy Link URL"
                        content={link.url}
                        shortcut={{ modifiers: ["cmd", "shift"], key: "c" }}
                      />
                    ) : null}
                    {att ? (
                      <>
                        <Action.OpenInBrowser
                          title="Open Attachment in Browser"
                          url={authenticatedAssetUrl(att.content_url)}
                          icon={Icon.Eye}
                        />
                        <Action.OpenInBrowser
                          title="Download Attachment in Browser"
                          url={getDownloadUrl(att.content_url)}
                          icon={Icon.Download}
                        />
                        <Action.CopyToClipboard
                          title="Copy Attachment URL"
                          content={resolveAssetUrl(att.content_url)}
                        />
                      </>
                    ) : null}
                    {ocrText ? (
                      <Action.CopyToClipboard
                        title="Copy Extracted OCR Text"
                        content={ocrText}
                        icon={Icon.TextCursor}
                      />
                    ) : null}
                    <Action
                      title={showingDetail ? "Hide Preview Pane" : "Show Preview Pane"}
                      icon={Icon.Sidebar}
                      shortcut={{ modifiers: ["cmd"], key: "d" }}
                      onAction={() => setShowingDetail((prev) => !prev)}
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
    </List>
  );
}
