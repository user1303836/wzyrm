import {
  Action,
  ActionPanel,
  Clipboard,
  Form,
  Icon,
  Toast,
  open,
  openExtensionPreferences,
  popToRoot,
  showToast,
} from "@raycast/api";
import { useEffect, useState } from "react";
import { Channel, getWzyrmChannelUrl, listChannels, postItem } from "./lib/api";

interface FormValues {
  channel: string;
  body: string;
  url: string;
  tags: string;
  pinned: boolean;
}

function isSingleUrl(text: string): boolean {
  const trimmed = text.trim();
  if (!trimmed || /\s/.test(trimmed)) return false;
  try {
    const parsed = new URL(trimmed);
    return parsed.protocol === "http:" || parsed.protocol === "https:";
  } catch {
    return false;
  }
}

function parseTags(raw: string): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const part of raw.split(/[\s,]+/)) {
    const clean = part.trim().replace(/^#+/, "").toLowerCase();
    if (clean && !seen.has(clean)) {
      seen.add(clean);
      out.push(clean);
    }
  }
  return out;
}

export default function QuickCaptureCommand() {
  const [channels, setChannels] = useState<Channel[]>([]);
  const [channel, setChannel] = useState("_");
  const [body, setBody] = useState("");
  const [url, setUrl] = useState("");
  const [tags, setTags] = useState("");
  const [pinned, setPinned] = useState(false);
  const [hubError, setHubError] = useState<string | null>(null);
  const [isLoading, setIsLoading] = useState(true);
  const [isSubmitting, setIsSubmitting] = useState(false);
  const [reloadNonce, setReloadNonce] = useState(0);

  useEffect(() => {
    const controller = new AbortController();

    async function loadClipboard() {
      const clip = await Clipboard.readText().catch(() => undefined);
      if (controller.signal.aborted || !clip || !clip.trim()) return;
      const trimmed = clip.trim();
      if (isSingleUrl(trimmed)) {
        setUrl(trimmed);
      } else if (trimmed.length <= 10000) {
        setBody(trimmed);
      }
    }

    loadClipboard();
    return () => controller.abort();
  }, []);

  useEffect(() => {
    const controller = new AbortController();
    setIsLoading(true);

    listChannels(controller.signal)
      .then((chs) => {
        if (controller.signal.aborted) return;
        setHubError(null);
        setChannels(chs);
        if (chs.length > 0 && !chs.some((c) => c.slug === "_")) {
          setChannel(chs[0].slug);
        }
      })
      .catch(async (err) => {
        if (controller.signal.aborted) return;
        const message = err instanceof Error ? err.message : String(err);
        setHubError(message);
        await showToast({
          style: Toast.Style.Failure,
          title: "Unable to reach wzyrm hub",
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
  }, [reloadNonce]);

  async function submit(values: FormValues, openAfter: boolean) {
    if (isSubmitting) return;
    const trimmedBody = values.body.trim();
    const trimmedUrl = values.url.trim();

    let combined = trimmedBody;
    if (trimmedUrl) {
      if (!combined) {
        combined = trimmedUrl;
      } else if (!combined.includes(trimmedUrl)) {
        combined = `${combined}\n${trimmedUrl}`;
      }
    }

    if (!combined) {
      await showToast({
        style: Toast.Style.Failure,
        title: "Nothing to save",
        message: "Enter a note or URL first.",
      });
      return;
    }

    const targetSlug = values.channel || "_";
    const parsedTags = parseTags(values.tags);

    setIsSubmitting(true);
    const toast = await showToast({ style: Toast.Style.Animated, title: `Saving to #${targetSlug}…` });
    try {
      const saved = await postItem(targetSlug, {
        body: combined,
        tags: parsedTags,
        pinned: values.pinned,
        source_device: "raycast",
      });
      const savedSlug = saved?.channel_slug || targetSlug;
      setHubError(null);
      toast.style = Toast.Style.Success;
      toast.title = `Saved to #${savedSlug}`;
      if (openAfter) {
        await open(getWzyrmChannelUrl(savedSlug));
      }
      await popToRoot();
    } catch (err) {
      const message = err instanceof Error ? err.message : String(err);
      setHubError(message);
      toast.style = Toast.Style.Failure;
      toast.title = "Capture failed";
      toast.message = message;
      toast.primaryAction = {
        title: "Open Extension Preferences",
        onAction: () => openExtensionPreferences(),
      };
    } finally {
      setIsSubmitting(false);
    }
  }

  const channelOptions =
    channels.length > 0
      ? channels
      : [{ id: "default", slug: "_", name: "_", icon: "", kind: "stream", default_view: "stream", item_count: 0, created_at: "" }];

  return (
    <Form
      isLoading={isLoading || isSubmitting}
      actions={
        <ActionPanel>
          <Action.SubmitForm
            title="Save to wzyrm"
            icon={Icon.CheckCircle}
            onSubmit={(values: FormValues) => submit(values, false)}
          />
          <Action.SubmitForm
            title="Save & Open in wzyrm"
            icon={Icon.Globe}
            shortcut={{ modifiers: ["cmd", "shift"], key: "enter" }}
            onSubmit={(values: FormValues) => submit(values, true)}
          />
          <Action
            title="Retry Connection"
            icon={Icon.ArrowClockwise}
            shortcut={{ modifiers: ["cmd"], key: "r" }}
            onAction={() => setReloadNonce((n) => n + 1)}
          />
          <Action
            title="Open Extension Preferences"
            icon={Icon.Gear}
            onAction={() => openExtensionPreferences()}
          />
          <Action
            title="Clear Fields"
            icon={Icon.Trash}
            shortcut={{ modifiers: ["cmd", "shift"], key: "backspace" }}
            onAction={() => {
              setBody("");
              setUrl("");
              setTags("");
              setPinned(false);
            }}
          />
        </ActionPanel>
      }
    >
      {hubError ? <Form.Description title="Hub Error" text={hubError} /> : null}

      <Form.Dropdown id="channel" title="Channel" value={channel} onChange={setChannel}>
        {channelOptions.map((ch) => (
          <Form.Dropdown.Item key={ch.id} value={ch.slug} title={`#${ch.slug}`} icon={Icon.Hashtag} />
        ))}
      </Form.Dropdown>

      <Form.TextArea
        id="body"
        title="Note"
        placeholder="Paste or type a note… (clipboard pre-fills automatically)"
        value={body}
        onChange={setBody}
        enableMarkdown
      />

      <Form.TextField
        id="url"
        title="Link"
        placeholder="https://example.com (optional)"
        value={url}
        onChange={setUrl}
      />

      <Form.TextField
        id="tags"
        title="Tags"
        placeholder="dev, inspo, read-later"
        value={tags}
        onChange={setTags}
      />

      <Form.Checkbox id="pinned" label="Pin item in channel" value={pinned} onChange={setPinned} />
    </Form>
  );
}
