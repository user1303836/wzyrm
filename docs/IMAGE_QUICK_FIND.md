# Image Quick Find — Architecture & Future Design

This document designs a lean, non-bloated path for **quick-finding images** in `wzyrm`—from screenshots containing text to unlabeled photos, UI mockups, and moodboard inspo—while preserving two non-negotiable rules:

1. **Core Product Philosophy (`Memory → Find → Act`):** Users drop screenshots and photos (`#inspo`, `#twt-download`, `#charts`) with zero captions and opaque filenames (`IMG_4821.PNG`). Finding "that pricing table screenshot" or "that red stage outfit photo" must feel as fast as searching text.
2. **Zero AI Mandatory (Obsidian Philosophy):** Core `wzyrmd` must remain a small, pure-Go, zero-CGO single binary with **zero bundled ML runtimes, zero required downloads, and zero cloud dependencies**. Every visual indexing tier beyond lightweight metadata is strictly opt-in and runs out-of-process.

---

## 1. What `wzyrm` Already Has Built In

`wzyrmd` was deliberately designed with clean seams for image search—no schema rewrite is needed to start:

| Existing Hook | Location | What It Already Does |
| :--- | :--- | :--- |
| `attachments.extracted_text` | `internal/db/schema.sql` | Stores recognized text, PDF text or captions. Optional `transcript_cues_json` preserves timings separately. |
| `items_fts` (SQLite FTS5) | `internal/db/db.go`, `internal/db/match.go` | Indexes `extracted_text` alongside `body`, `filenames`, `link_text` and `tags`. Search returns the source and excerpt for the best matching passage. |
| `PATCH /api/v1/attachments/{id}/text` | `internal/api/uploads.go` | Updates `extracted_text`, re-indexes `items_fts` and publishes an event on the live bus. |
| Derived `800px` JPEG thumbnails | `internal/media/processor.go`, `internal/media/metadata.go` | Provides small local inputs for visual backfill and optional indexers. |
| Out-of-process Plugin Manager | `internal/plugins/manager.go` | Watches `~/.wzyrm/plugins/*.toml`, fires event triggers (`attachment.ready`, `item.created`) with JSON on `stdin`, and exposes manual UI actions (e.g., backfill). |
| Content-addressed `blob_hash` | `internal/db/visual.go` | Recognizes exact copies and reuses an indexed signature for identical bytes. |

---

## 2. The Progressive Opt-In Ladder (Three Tiers)

Rather than shipping one monolithic "AI image search" engine, `wzyrm` layers three independent, composable capabilities. Users enable only what they want.

```mermaid
flowchart LR
    Ingest["Image Drop -> wzyrmd"] --> Thumb["Derived 800px Thumb"]
    Thumb --> T0["Tier 0: Core Metadata (Always On, 0 MB)\nColor buckets, aspect, screenshot flag, dHash"]
    Thumb -. "attachment.ready (opt-in)" .-> T1["Tier 1: Local OS OCR Plugin (0 MB model)\nApple Vision / WinRT / Tesseract"]
    Thumb -. "attachment.ready (opt-in)" .-> T2["Tier 2: Local Visual Sidecar (~150-350 MB)\nSigLIP 2 / MobileCLIP + sqlite-vec\n(or local VLM captioner)"]

    T0 --> DB["wzyrm.db (SQLite + FTS5)"]
    T1 -- "PATCH /attachments/:id/text" --> DB
    T2 --> Vec["derived/vectors.db (regenerable)"]

    Query["Quick Find (Cmd+K)"] --> FTS["FTS5 Lexical + OCR + Filters"]
    Query -. "if Tier 2 enabled (<120ms budget)" .-> Sidecar["Visual Search Provider"]
    FTS --> Merge["Hybrid RRF Merge -> Results"]
    Sidecar -.-> Merge
```

---

### Tier 0 — Built-in visual search

The Go media processor computes a 64-bit difference hash and a palette of up to five colors while the image is already decoded. It stores `dhash` as 16 hexadecimal digits alongside `dominant_colors` in attachment metadata. A partial SQLite index tracks image hashes. A visual search starts a lazy backfill for older images, using a local thumbnail where available. Quick Find refreshes the results while the hub finishes scanning.

* `color:blue` compares each palette color with reference colors in CIELAB. A hex filter such as `color:#255bbf` includes nearby colors within 18 units of CIE76 distance. Quick Find derives swatches from the visible matches. An Inspector swatch starts a color search, and a right-click copies its hex value.
* `orient:portrait`, `orient:landscape` and `orient:square` compare known dimensions. `aspect:` is an alias. `is:screenshot` uses filename, metadata and common PNG screen proportions. These are hints and can include other screen-sized graphics.
* **More like this** compares a saved image with the rest of the library. Dropping an image into Quick Find sends a temporary reference to the configured hub. SHA-256 identifies exact copies. Other candidates rank by the Hamming distance between hashes plus a weighted palette distance. Resizing and recompression often work well. Crops, rotations and unrelated images of the same subject can differ substantially.

The [search API](ARCHITECTURE.md#7-agent-native--plugin-architecture) exposes both workflows. The optional OCR and semantic search designs below are independent of the built-in comparison.

---

### Tier 1 — Native On-Device OCR Plugin (Highest ROI, ~0 MB Model Download)

In a personal inbox (`#dev-inspo`, `#notes`, `#charts`, `#twt-download`), **~70–80% of hard-to-find images contain text**: tweets, error dialogs, code snippets, slides, receipts, chart axes, book pages, or UI copy.

Because `PATCH /api/v1/attachments/{id}/text` and `items_fts` **already exist**, Tier 1 requires **zero changes to `wzyrmd` core**—only a tiny opt-in plugin in `~/.wzyrm/plugins/ocr.toml`.

#### Platform Backends (All 100% Local, Offline)
* **macOS (Apple Silicon & Intel) — Recommended:** A tiny compiled Swift CLI helper (`wzyrm-ocr-macos`, ~70 lines of Swift using `Vision.VNRecognizeTextRequest` with `recognitionLevel = .accurate` and `automaticallyDetectsLanguage = true`).
  * Runs on the Apple Neural Engine in **~40–80 ms per image**.
  * **0 MB extra model download** (ships with macOS).
  * Handles English, CJK (Korean/Japanese/Chinese—important for multilingual feeds), rotated text, and dense UI screenshots accurately.
* **Windows 10/11:** Thin WinRT helper calling `Windows.Media.Ocr.OcrEngine` (0 MB download, built into Windows).
* **Linux / Headless NAS:** Calls system `tesseract` CLI (or optional `rapidocr` ONNX binary).

#### Concrete Plugin Contract (`~/.wzyrm/plugins/ocr.toml`)
```toml
name = "local-ocr"
description = "On-device text extraction for screenshots and photos (Apple Vision / WinRT / Tesseract)"

[[triggers]]
event = "attachment.ready"
command = ["/usr/local/bin/wzyrm-ocr-worker"]

[[actions]]
id = "backfill"
label = "Index Unscanned Images (OCR)"
scope = "channel"
command = ["/usr/local/bin/wzyrm-ocr-worker", "--backfill"]
```

**Worker flow:**
1. Reads `attachment.ready` event JSON from `stdin`. Ignores non-images (or optional PDFs).
2. Checks local cache keyed by `blob_hash` (if already OCR'd previously, reuses cached text immediately).
3. Fetches `GET /api/v1/attachments/{id}/thumb` (or reads local `blobs/` path directly if running on the hub host; uses original file for high-DPI small-text screenshots).
4. Runs OS OCR → normalizes whitespace → sends `PATCH /api/v1/attachments/{id}/text` with `{"extracted_text": "..."}`.
5. `wzyrmd` updates `items_fts` immediately; the screenshot is now searchable in `Cmd+K` with highlighted matching snippets!

---

### Tier 2 — Opt-In Local Semantic Visual Search (Zero-Caption Photos & Moodboards)

Covers the remaining **~20–30%** of searches where the image contains **no readable text**—e.g., *"purple concert lighting"*, *"brutalist concrete lobby"*, *"analog synth knobs"*, *"light mode sidebar layout"*.

#### Two Clean Modes (User Picks One—Both Stay Out-of-Process)

| Approach | Local Model Examples | Footprints & Speed (Apple Silicon) | Strengths | Tradeoffs |
| :--- | :--- | :--- | :--- | :--- |
| **Option A: Dual-Encoder Embeddings (Recommended)** | **SigLIP 2** (`siglip2-base-patch16-224`, INT8/FP16 ONNX or CoreML) or **MobileCLIP-S2** (CoreML) | ~140–320 MB model; **~8–25 ms/image** on ANE; **<3 ms** query over 10k images | True arbitrary text-to-image search, instant **"Find Similar"** image-to-image, multilingual (SigLIP 2), ultra-fast batch indexing | Requires a tiny vector sidecar store (`derived/vectors.db` via `sqlite-vec`) |
| **Option B: Local VLM Auto-Captioner → FTS5** | FastVLM / SmolVLM / Qwen2.5-VL via Ollama or `llama.cpp` (or Hermes) | ~1–4 GB if user already runs local LLMs; ~250–800 ms/image | **Zero vector DB needed**—writes concise factual description + visual tags straight to `extracted_text` / `item_tags`; 100% human-readable & editable | Slower; can miss visual details the caption didn't mention; no image-to-image similarity |

#### Why Option A + `sqlite-vec` Sidecar Is So Clean
* **Zero infrastructure:** No Docker, no Qdrant, no Milvus, no Chroma. Just a single regenerable file at `~/.wzyrm/derived/vectors.db` managed by the optional `wzyrm-vision` sidecar (written in Swift/CoreML, Rust+ORT, or Python+ONNX).
* **Keeps `wzyrmd` pure Go / zero CGO:** Because `sqlite-vec` is a C extension and ML inference needs CoreML/ONNX, running it inside the optional `wzyrm-vision` sidecar keeps `wzyrmd` completely pure Go and tiny.
* **Tiny quantized footprint:** Using `sqlite-vec` INT8 scalar quantization (`vec0`), **10,000 images × 768 dims × 1 byte ≈ 7.6 MB** total index size. Exact SIMD brute-force KNN takes **<3 ms**—no approximate graph tuning or index corruption.
* **Regenerable by design:** Because vectors live under `~/.wzyrm/derived/` keyed by `blob_hash`, deleting `derived/` never loses user data; the sidecar rebuilds lazily in the background.

---

## 3. Clean Hub ↔ Search Provider Hook (Minimal Core API Extension)

To integrate Tier 2 cleanly without coupling `wzyrmd` to any model or runtime, add one minimal, generic **Search Provider** hook in a future phase:

### 3.1 Configuration (`~/.wzyrm/config.toml` or plugin manifest)
```toml
[search.visual_provider]
enabled = false                         # strictly off by default
endpoint = "http://127.0.0.1:7434"      # local wzyrm-vision sidecar
timeout_ms = 120                        # hard latency cap; never slows down Quick Find
```

### 3.2 Sidecar HTTP Contract (2 Tiny Endpoints)
* **`POST /search/text`** — `{ "query": "minimalist light sidebar", "limit": 24, "channel_slug": "dev-inspo" }`
  * Returns: `{ "hits": [{ "attachment_id": "...", "item_id": "...", "blob_hash": "...", "score": 0.84 }] }`
* **`POST /search/similar`** — `{ "attachment_id": "...", "blob_hash": "...", "limit": 24 }`
  * Returns the same `hits` array for 1-click **"Find visually similar"** from Lightbox or hover menu.

### 3.3 Hybrid Ranking & Graceful Fallback
1. `GET /api/v1/search?q=...` always runs **SQLite FTS5** (body, filename, tags, link text, Tier 1 OCR text) first—guaranteed fast and deterministic.
2. If `visual_provider.enabled` is true and the query has free-text terms (and either `mode=visual` / `~query` / `type:image` is set, OR FTS5 returns fewer than 10 hits), `wzyrmd` queries the local sidecar in parallel under the **120 ms timeout**.
3. Results are merged cleanly—never displacing exact lexical matches:
   * **Exact FTS5 / OCR / filename / tag hits** appear first in the primary list (using **Reciprocal Rank Fusion** when an item matches both lexical and visual signals).
   * **Pure visual matches** appear either blended below a clear relevance threshold or in a compact horizontal **"Visual matches"** thumbnail strip inside `QuickFind.svelte`, so users immediately recognize *why* an image matched and can click, jump, or drag it straight out into Figma.
4. If the sidecar is stopped, crashed, or slow (>120 ms), `wzyrmd` silently returns FTS5 results with zero errors and zero UI lag.

---

## 4. UX & Operational Guardrails

* **Make OCR / Visual Search feel invisible, not "AI-branded":**
  * In Settings → `Search & Indexing` (progressive disclosure), present simple plain-English toggles:
    * `Read text in screenshots & images (On-device OCR)` — `"Finds text inside screenshots using macOS/Windows built-in recognition. Never leaves your device."`
    * `Visual image search (Optional local plugin)` — shows download size upfront (`~180 MB local model`), install/enable toggle, and live quiet progress (`Indexed 412 / 412 images`) rather than a scary setup manual.
  * Never put sparkle (`✨`) icons or "AI Search" badges in `QuickFind`. It is just **Search** that works the way human memory works.
* **Resource & thermal discipline:**
  * Run background indexing at low OS priority (`nice` / QoS Utility), single worker on battery, max 2 workers on AC power.
  * Always feed the `800px` derived thumbnail to Tier 2 encoders (never raw 40 MB files).
  * Deduplicate by `blob_hash` and debounce retries on corrupt files.
* **Privacy by construction:**
  * Zero telemetry, zero cloud image uploads by default. Users who *want* a remote VLM or Hermes captioner can explicitly point a plugin at it.

---

## 5. Future plugin work

1. Package an optional macOS OCR helper that writes to `PATCH /api/v1/attachments/{id}/text`. Quick Find already shows highlighted excerpts for recognized text.
2. Add the optional `search.visual_provider` hook for semantic results alongside the built-in comparison.
3. **Opt-in local semantic sidecar (`wzyrm-vision`)**
   * Package optional `wzyrm-vision` sidecar (CoreML MobileCLIP-S2 / ONNX SigLIP 2 + `sqlite-vec` INT8 in `~/.wzyrm/derived/vectors.db`) installable on demand via `wzyrm plugin enable vision`.
   * Wire **"Find Similar"** in `Lightbox.svelte` and the horizontal **"Visual matches"** strip in `QuickFind.svelte`.
