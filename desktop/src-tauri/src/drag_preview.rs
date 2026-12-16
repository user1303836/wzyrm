use std::io::Cursor;
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicU64, Ordering};

use image::imageops::FilterType;
use image::{DynamicImage, GenericImageView, ImageFormat, Rgba, RgbaImage};

#[cfg(target_os = "macos")]
const PREVIEW_SCALE: f32 = 2.0;
#[cfg(not(target_os = "macos"))]
const PREVIEW_SCALE: f32 = 1.0;

#[cfg(target_os = "macos")]
const MACOS_RETINA_PPM: u32 = 5669; // 144 DPI = 2x logical points for NSImage

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum PreviewKind {
    Image,
    Video,
    Audio,
    File,
}

#[derive(Debug, Clone)]
pub struct PreviewItemInput {
    pub staged_path: PathBuf,
    pub filename: String,
    pub kind: PreviewKind,
    pub thumb_path: Option<PathBuf>,
}

pub fn infer_preview_kind(explicit_kind: Option<&str>, filename: &str) -> PreviewKind {
    if let Some(raw) = explicit_kind.map(str::trim) {
        if raw.eq_ignore_ascii_case("image") {
            return PreviewKind::Image;
        }
        if raw.eq_ignore_ascii_case("video") {
            return PreviewKind::Video;
        }
        if raw.eq_ignore_ascii_case("audio") {
            return PreviewKind::Audio;
        }
        if raw.eq_ignore_ascii_case("file") || raw.eq_ignore_ascii_case("document") {
            return PreviewKind::File;
        }
    }

    let ext = Path::new(filename)
        .extension()
        .and_then(|e| e.to_str())
        .map(|s| s.to_ascii_lowercase());
    match ext.as_deref() {
        Some("png" | "jpg" | "jpeg" | "gif" | "webp" | "bmp" | "tif" | "tiff" | "heic" | "avif") => {
            PreviewKind::Image
        }
        Some("mp4" | "mov" | "m4v" | "webm" | "mkv" | "avi") => PreviewKind::Video,
        Some("wav" | "mp3" | "flac" | "m4a" | "aac" | "ogg" | "opus" | "aiff" | "aif") => {
            PreviewKind::Audio
        }
        _ => PreviewKind::File,
    }
}

fn load_image_from_path(path: &Path) -> Option<DynamicImage> {
    let mut reader = image::ImageReader::open(path)
        .ok()?
        .with_guessed_format()
        .ok()?;
    let mut limits = image::Limits::default();
    limits.max_alloc = Some(64 * 1024 * 1024);
    reader.limits(limits);
    match reader.decode() {
        Ok(img) => return Some(img),
        Err(image::ImageError::Limits(_)) => return None,
        Err(_) => {}
    }
    #[cfg(target_os = "macos")]
    {
        if let Some(png) = decode_macos_image_to_png(path, 256) {
            return image::load_from_memory(&png).ok();
        }
    }
    None
}

#[cfg(target_os = "macos")]
fn decode_macos_image_to_png(path: &Path, max_px: usize) -> Option<Vec<u8>> {
    use objc2::AnyThread;
    use objc2_app_kit::NSImage;
    use objc2_foundation::NSString;

    objc2::rc::autoreleasepool(|_| {
        let path_str = path.to_str()?;
        let ns_path = NSString::from_str(path_str);
        let img = NSImage::initWithContentsOfFile(NSImage::alloc(), &ns_path)?;
        let sz = img.size();
        if sz.width <= 0.0 || sz.height <= 0.0 {
            return None;
        }
        let scale = (max_px as f64 / sz.width.max(sz.height)).min(1.0);
        let w = (sz.width * scale).round().clamp(16.0, max_px as f64) as usize;
        let h = (sz.height * scale).round().clamp(16.0, max_px as f64) as usize;
        crate::icons::render_nsimage_rect_to_png(&img, w, h)
    })
}

fn load_os_file_icon_rgba(filename: &str, staged_path: &Path) -> Option<RgbaImage> {
    #[cfg(target_os = "macos")]
    {
        let ext = Path::new(filename)
            .extension()
            .and_then(|e| e.to_str())
            .and_then(crate::icons::sanitize_extension);
        let usable_local = if crate::icons::should_use_local_path_for_icon(staged_path, ext.as_deref())
        {
            Some(staged_path)
        } else {
            None
        };
        let png = crate::icons::extract_file_type_icon_png(ext.as_deref(), usable_local)?;
        image::load_from_memory(&png).ok().map(|i| i.to_rgba8())
    }
    #[cfg(not(target_os = "macos"))]
    {
        let _ = (filename, staged_path);
        None
    }
}

fn resize_cover(src: &DynamicImage, target_w: u32, target_h: u32) -> RgbaImage {
    let (sw, sh) = src.dimensions();
    if sw == 0 || sh == 0 || target_w == 0 || target_h == 0 {
        return RgbaImage::new(target_w.max(1), target_h.max(1));
    }
    let src_ratio = sw as f32 / sh as f32;
    let dst_ratio = target_w as f32 / target_h as f32;

    let (crop_x, crop_y, crop_w, crop_h) = if src_ratio > dst_ratio {
        let new_w = ((sh as f32 * dst_ratio).round() as u32).clamp(1, sw);
        ((sw - new_w) / 2, 0, new_w, sh)
    } else {
        let new_h = ((sw as f32 / dst_ratio).round() as u32).clamp(1, sh);
        (0, (sh - new_h) / 2, sw, new_h)
    };

    let cropped = src.crop_imm(crop_x, crop_y, crop_w, crop_h);
    cropped
        .resize_exact(target_w, target_h, FilterType::Lanczos3)
        .to_rgba8()
}

fn fit_single_dimensions(sw: u32, sh: u32, max_pt: f32) -> (u32, u32) {
    let aspect = (sw.max(1) as f32 / sh.max(1) as f32).clamp(0.45, 2.22);
    let (w_pt, h_pt) = if aspect >= 1.0 {
        (max_pt, (max_pt / aspect).max(48.0))
    } else {
        ((max_pt * aspect).max(48.0), max_pt)
    };
    let w = (w_pt * PREVIEW_SCALE).round() as u32;
    let h = (h_pt * PREVIEW_SCALE).round() as u32;
    (w.max(24), h.max(24))
}

#[inline]
fn blend_pixel(dst: &mut Rgba<u8>, src: [u8; 4]) {
    let sa = src[3] as f32 / 255.0;
    if sa <= 0.0 {
        return;
    }
    if sa >= 1.0 && dst[3] == 255 {
        *dst = Rgba(src);
        return;
    }
    let da = dst[3] as f32 / 255.0;
    let out_a = sa + da * (1.0 - sa);
    if out_a <= 0.0 {
        *dst = Rgba([0, 0, 0, 0]);
        return;
    }
    for c in 0..3 {
        let sc = src[c] as f32 / 255.0;
        let dc = dst[c] as f32 / 255.0;
        let oc = (sc * sa + dc * da * (1.0 - sa)) / out_a;
        dst[c] = (oc * 255.0).round().clamp(0.0, 255.0) as u8;
    }
    dst[3] = (out_a * 255.0).round().clamp(0.0, 255.0) as u8;
}

#[inline]
fn sd_rounded_box(px: f32, py: f32, hx: f32, hy: f32, r: f32) -> f32 {
    let qx = px.abs() - (hx - r);
    let qy = py.abs() - (hy - r);
    let out = qx.max(0.0).hypot(qy.max(0.0));
    let inside = qx.max(qy).min(0.0);
    out + inside - r
}

fn sample_bilinear(img: &RgbaImage, x: f32, y: f32) -> [u8; 4] {
    let w = img.width() as i32;
    let h = img.height() as i32;
    if w <= 0 || h <= 0 {
        return [0, 0, 0, 0];
    }
    let x0 = x.floor() as i32;
    let y0 = y.floor() as i32;
    let fx = x - x0 as f32;
    let fy = y - y0 as f32;

    let get = |ix: i32, iy: i32| -> [f32; 4] {
        let cx = ix.clamp(0, w - 1) as u32;
        let cy = iy.clamp(0, h - 1) as u32;
        let p = img.get_pixel(cx, cy).0;
        let a = p[3] as f32 / 255.0;
        [p[0] as f32 * a, p[1] as f32 * a, p[2] as f32 * a, a]
    };

    let p00 = get(x0, y0);
    let p10 = get(x0 + 1, y0);
    let p01 = get(x0, y0 + 1);
    let p11 = get(x0 + 1, y0 + 1);

    let mut acc = [0.0f32; 4];
    for i in 0..4 {
        let top = p00[i] + (p10[i] - p00[i]) * fx;
        let bot = p01[i] + (p11[i] - p01[i]) * fx;
        acc[i] = top + (bot - top) * fy;
    }
    if acc[3] <= 1e-4 {
        return [0, 0, 0, 0];
    }
    [
        (acc[0] / acc[3]).round().clamp(0.0, 255.0) as u8,
        (acc[1] / acc[3]).round().clamp(0.0, 255.0) as u8,
        (acc[2] / acc[3]).round().clamp(0.0, 255.0) as u8,
        (acc[3] * 255.0).round().clamp(0.0, 255.0) as u8,
    ]
}

fn draw_play_badge(img: &mut RgbaImage, cx: f32, cy: f32, radius: f32) {
    let w = img.width();
    let h = img.height();
    let ring = (1.0 * PREVIEW_SCALE).max(1.0);
    let min_x = (cx - radius - 3.0).floor().max(0.0) as u32;
    let max_x = (cx + radius + 3.0).ceil().min((w - 1) as f32) as u32;
    let min_y = (cy - radius - 3.0).floor().max(0.0) as u32;
    let max_y = (cy + radius + 3.0).ceil().min((h - 1) as f32) as u32;

    // Right-pointing equilateral play triangle shifted slightly right for optical centering.
    let tri_r = radius * 0.46;
    let shift_x = radius * 0.08;
    let v0 = (cx + shift_x - tri_r * 0.62, cy - tri_r * 0.85);
    let v1 = (cx + shift_x - tri_r * 0.62, cy + tri_r * 0.85);
    let v2 = (cx + shift_x + tri_r * 0.92, cy);

    for y in min_y..=max_y {
        for x in min_x..=max_x {
            let px = x as f32 + 0.5;
            let py = y as f32 + 0.5;
            let d = (px - cx).hypot(py - cy) - radius;
            if d < 1.2 {
                let circle_a = (0.5 - d).clamp(0.0, 1.0);
                let dst = img.get_pixel_mut(x, y);
                blend_pixel(dst, [14, 16, 22, (circle_a * 168.0).round() as u8]);

                let ring_d = (d + ring * 0.5).abs() - ring * 0.5;
                let ring_a = (0.5 - ring_d).clamp(0.0, 1.0);
                if ring_a > 0.0 {
                    blend_pixel(dst, [255, 255, 255, (ring_a * 125.0).round() as u8]);
                }

                let td = sd_triangle(px, py, v0, v1, v2);
                let tri_a = (0.5 - td).clamp(0.0, 1.0);
                if tri_a > 0.0 {
                    blend_pixel(dst, [255, 255, 255, (tri_a * 245.0).round() as u8]);
                }
            }
        }
    }
}

fn sd_segment(px: f32, py: f32, ax: f32, ay: f32, bx: f32, by: f32) -> f32 {
    let pax = px - ax;
    let pay = py - ay;
    let bax = bx - ax;
    let bay = by - ay;
    let denom = bax * bax + bay * bay;
    let h = if denom > 1e-6 {
        ((pax * bax + pay * bay) / denom).clamp(0.0, 1.0)
    } else {
        0.0
    };
    (pax - bax * h).hypot(pay - bay * h)
}

fn sd_triangle(
    px: f32,
    py: f32,
    p0: (f32, f32),
    p1: (f32, f32),
    p2: (f32, f32),
) -> f32 {
    let e0 = (p1.0 - p0.0, p1.1 - p0.1);
    let e1 = (p2.0 - p1.0, p2.1 - p1.1);
    let e2 = (p0.0 - p2.0, p0.1 - p2.1);

    let d0 = sd_segment(px, py, p0.0, p0.1, p1.0, p1.1);
    let d1 = sd_segment(px, py, p1.0, p1.1, p2.0, p2.1);
    let d2 = sd_segment(px, py, p2.0, p2.1, p0.0, p0.1);
    let dist = d0.min(d1).min(d2);

    let c0 = e0.0 * (py - p0.1) - e0.1 * (px - p0.0);
    let c1 = e1.0 * (py - p1.1) - e1.1 * (px - p1.0);
    let c2 = e2.0 * (py - p2.1) - e2.1 * (px - p2.0);
    let inside = (c0 >= 0.0 && c1 >= 0.0 && c2 >= 0.0) || (c0 <= 0.0 && c1 <= 0.0 && c2 <= 0.0);
    if inside {
        -dist
    } else {
        dist
    }
}

fn fill_vertical_gradient(w: u32, h: u32, top: [u8; 3], bot: [u8; 3]) -> RgbaImage {
    let mut img = RgbaImage::new(w, h);
    let denom = (h.saturating_sub(1)).max(1) as f32;
    for y in 0..h {
        let t = y as f32 / denom;
        let px = Rgba([
            (top[0] as f32 + (bot[0] as f32 - top[0] as f32) * t).round() as u8,
            (top[1] as f32 + (bot[1] as f32 - top[1] as f32) * t).round() as u8,
            (top[2] as f32 + (bot[2] as f32 - top[2] as f32) * t).round() as u8,
            255,
        ]);
        for x in 0..w {
            img.put_pixel(x, y, px);
        }
    }
    img
}

fn composite_centered(dst: &mut RgbaImage, overlay: &RgbaImage, max_w: u32, max_h: u32) {
    let (ow, oh) = overlay.dimensions();
    if ow == 0 || oh == 0 {
        return;
    }
    let scale = (max_w as f32 / ow as f32).min(max_h as f32 / oh as f32);
    let rw = (ow as f32 * scale).round().max(1.0) as u32;
    let rh = (oh as f32 * scale).round().max(1.0) as u32;
    let resized = DynamicImage::ImageRgba8(overlay.clone())
        .resize_exact(rw, rh, FilterType::Lanczos3)
        .to_rgba8();

    let ox = (dst.width().saturating_sub(rw)) / 2;
    let oy = (dst.height().saturating_sub(rh)) / 2;
    for y in 0..rh {
        for x in 0..rw {
            let p = resized.get_pixel(x, y).0;
            blend_pixel(dst.get_pixel_mut(ox + x, oy + y), p);
        }
    }
}

fn render_audio_fallback_card(w: u32, h: u32) -> RgbaImage {
    let mut img = fill_vertical_gradient(w, h, [28, 31, 38], [18, 20, 26]);
    let heights = [0.24f32, 0.46, 0.72, 0.54, 0.84, 0.62, 0.38, 0.56, 0.28];
    let count = heights.len() as f32;
    let pad_x = w as f32 * 0.16;
    let usable_w = w as f32 - pad_x * 2.0;
    let step = usable_w / count;
    let bar_w = (step * 0.52).max(2.0);
    let cy = h as f32 * 0.5;
    let max_bar_h = h as f32 * 0.58;

    for (i, &frac) in heights.iter().enumerate() {
        let bx = pad_x + (i as f32 + 0.5) * step;
        let bh = (max_bar_h * frac).max(bar_w);
        let hx = bar_w * 0.5;
        let hy = bh * 0.5;
        let r = hx;
        let min_x = (bx - hx - 2.0).floor().max(0.0) as u32;
        let max_x = (bx + hx + 2.0).ceil().min((w - 1) as f32) as u32;
        let min_y = (cy - hy - 2.0).floor().max(0.0) as u32;
        let max_y = (cy + hy + 2.0).ceil().min((h - 1) as f32) as u32;
        for y in min_y..=max_y {
            for x in min_x..=max_x {
                let d = sd_rounded_box(x as f32 + 0.5 - bx, y as f32 + 0.5 - cy, hx, hy, r);
                let a = (0.5 - d).clamp(0.0, 1.0);
                if a > 0.0 {
                    blend_pixel(img.get_pixel_mut(x, y), [238, 240, 244, (a * 235.0).round() as u8]);
                }
            }
        }
    }
    img
}

fn render_generic_file_card(w: u32, h: u32) -> RgbaImage {
    let mut img = fill_vertical_gradient(w, h, [250, 250, 252], [236, 238, 243]);
    let cx = w as f32 * 0.5;
    let cy = h as f32 * 0.5;
    let doc_hx = w as f32 * 0.22;
    let doc_hy = h as f32 * 0.28;
    let r = (3.5 * PREVIEW_SCALE).max(2.0);
    for y in 0..h {
        for x in 0..w {
            let px = x as f32 + 0.5 - cx;
            let py = y as f32 + 0.5 - cy;
            let d = sd_rounded_box(px, py, doc_hx, doc_hy, r);
            if d < 1.5 {
                let fill_a = (0.5 - d).clamp(0.0, 1.0);
                blend_pixel(img.get_pixel_mut(x, y), [255, 255, 255, (fill_a * 255.0).round() as u8]);
                let stroke = (d.abs() - 0.8 * PREVIEW_SCALE).max(0.0);
                let stroke_a = (0.8 - stroke).clamp(0.0, 1.0);
                if stroke_a > 0.0 {
                    blend_pixel(img.get_pixel_mut(x, y), [148, 154, 166, (stroke_a * 220.0).round() as u8]);
                }
            }
        }
    }
    // Subtle placeholder document lines inside the sheet glyph.
    let line_h = (1.8 * PREVIEW_SCALE).max(1.5);
    for (idx, frac_w) in [0.56f32, 0.72, 0.44].iter().enumerate() {
        let ly = cy - doc_hy * 0.35 + idx as f32 * doc_hy * 0.36;
        let lx0 = cx - doc_hx * 0.58;
        let lx1 = lx0 + doc_hx * 1.16 * frac_w;
        for y in (ly - line_h).max(0.0) as u32..=(ly + line_h).min((h - 1) as f32) as u32 {
            for x in (lx0 - 1.0).max(0.0) as u32..=(lx1 + 1.0).min((w - 1) as f32) as u32 {
                let d = sd_segment(x as f32 + 0.5, y as f32 + 0.5, lx0, ly, lx1, ly) - line_h * 0.45;
                let a = (0.5 - d).clamp(0.0, 1.0);
                if a > 0.0 {
                    blend_pixel(img.get_pixel_mut(x, y), [158, 164, 176, (a * 200.0).round() as u8]);
                }
            }
        }
    }
    img
}

fn preview_image(item: &PreviewItemInput) -> Option<DynamicImage> {
    match item.kind {
        PreviewKind::Image => item
            .thumb_path
            .as_deref()
            .and_then(load_image_from_path)
            .or_else(|| load_image_from_path(&item.staged_path)),
        PreviewKind::Video => item.thumb_path.as_deref().and_then(load_image_from_path),
        _ => None,
    }
}

fn render_item_content_card(
    item: &PreviewItemInput,
    media: Option<DynamicImage>,
    card_w: u32,
    card_h: u32,
    is_clump: bool,
) -> RgbaImage {
    match item.kind {
        PreviewKind::Image => media
            .map(|img| resize_cover(&img, card_w, card_h))
            .unwrap_or_else(|| render_generic_file_card(card_w, card_h)),
        PreviewKind::Video => {
            let mut base = media
                .map(|img| resize_cover(&img, card_w, card_h))
                .unwrap_or_else(|| fill_vertical_gradient(card_w, card_h, [30, 33, 42], [17, 19, 25]));
            let r = (card_w.min(card_h) as f32 * if is_clump { 0.21 } else { 0.19 }).max(10.0);
            draw_play_badge(&mut base, card_w as f32 * 0.5, card_h as f32 * 0.5, r);
            base
        }
        PreviewKind::Audio => {
            if let Some(os_icon) = load_os_file_icon_rgba(&item.filename, &item.staged_path) {
                let mut tile = fill_vertical_gradient(card_w, card_h, [252, 252, 254], [238, 240, 245]);
                let icon_box = (card_w.min(card_h) as f32 * 0.72).round() as u32;
                composite_centered(&mut tile, &os_icon, icon_box, icon_box);
                return tile;
            }
            render_audio_fallback_card(card_w, card_h)
        }
        PreviewKind::File => {
            if let Some(os_icon) = load_os_file_icon_rgba(&item.filename, &item.staged_path) {
                let mut tile = fill_vertical_gradient(card_w, card_h, [252, 252, 254], [238, 240, 245]);
                let icon_box = (card_w.min(card_h) as f32 * 0.72).round() as u32;
                composite_centered(&mut tile, &os_icon, icon_box, icon_box);
                return tile;
            }
            render_generic_file_card(card_w, card_h)
        }
    }
}

struct CardBlitParams {
    cx: f32,
    cy: f32,
    angle_deg: f32,
    corner_radius: f32,
    shadow_alpha: f32,
    shadow_blur: f32,
    shadow_dy: f32,
}

fn blit_rounded_card(canvas: &mut RgbaImage, card: &RgbaImage, params: CardBlitParams) {
    let cw = canvas.width();
    let ch = canvas.height();
    let sw = card.width() as f32;
    let sh = card.height() as f32;
    let hx = sw * 0.5;
    let hy = sh * 0.5;
    let rad = params.angle_deg.to_radians();
    let cos_a = rad.cos();
    let sin_a = rad.sin();
    let inner_rim = (1.0 * PREVIEW_SCALE).max(1.0);
    let outer_rim = (1.0 * PREVIEW_SCALE).max(1.0);

    let bound_r = hx.hypot(hy) + params.shadow_blur * 2.0 + params.shadow_dy.abs() + 4.0;
    let min_x = (params.cx - bound_r).floor().max(0.0) as u32;
    let max_x = (params.cx + bound_r).ceil().min((cw - 1) as f32) as u32;
    let min_y = (params.cy - bound_r).floor().max(0.0) as u32;
    let max_y = (params.cy + bound_r).ceil().min((ch - 1) as f32) as u32;

    // Pass 1: Soft drop shadow beneath the card.
    if params.shadow_alpha > 0.0 && params.shadow_blur > 0.0 {
        for y in min_y..=max_y {
            for x in min_x..=max_x {
                let dx = (x as f32 + 0.5) - params.cx;
                let dy = (y as f32 + 0.5) - (params.cy + params.shadow_dy);
                let lx = dx * cos_a + dy * sin_a;
                let ly = -dx * sin_a + dy * cos_a;
                let d = sd_rounded_box(lx, ly, hx, hy, params.corner_radius);
                if d < params.shadow_blur * 2.2 {
                    let t = (d.max(0.0) / params.shadow_blur).min(2.5);
                    let falloff = (-t * t * 1.4).exp();
                    let a = (params.shadow_alpha * falloff * 255.0).round() as u8;
                    if a > 0 {
                        blend_pixel(canvas.get_pixel_mut(x, y), [8, 10, 16, a]);
                    }
                }
            }
        }
    }

    // Pass 2: Anti-aliased rotated card fill + crisp light inner rim + dark hairline outer border.
    for y in min_y..=max_y {
        for x in min_x..=max_x {
            let dx = (x as f32 + 0.5) - params.cx;
            let dy = (y as f32 + 0.5) - params.cy;
            let lx = dx * cos_a + dy * sin_a;
            let ly = -dx * sin_a + dy * cos_a;
            let d = sd_rounded_box(lx, ly, hx, hy, params.corner_radius);

            if d < outer_rim + 1.0 {
                let dst = canvas.get_pixel_mut(x, y);

                let fill_cov = (0.5 - d).clamp(0.0, 1.0);
                if fill_cov > 0.0 {
                    let mut sample = sample_bilinear(card, lx + hx - 0.5, ly + hy - 0.5);
                    sample[3] = (sample[3] as f32 * fill_cov).round() as u8;
                    blend_pixel(dst, sample);

                    // Subtle light inner hairline so dark images separate on dark DAW/Figma surfaces.
                    if d > -inner_rim - 1.0 {
                        let inner_cov = ((d + inner_rim + 0.5).clamp(0.0, 1.0)) * fill_cov;
                        if inner_cov > 0.0 {
                            blend_pixel(dst, [255, 255, 255, (inner_cov * 140.0).round() as u8]);
                        }
                    }
                }

                // Crisp outer hairline so light cards separate cleanly on light desktops.
                let border_d = (d - outer_rim * 0.45).abs() - outer_rim * 0.5;
                let border_cov = (0.5 - border_d).clamp(0.0, 1.0);
                if border_cov > 0.0 {
                    blend_pixel(dst, [12, 15, 22, (border_cov * 64.0).round() as u8]);
                }
            }
        }
    }
}

fn sd_arc(px: f32, py: f32, cx: f32, cy: f32, radius: f32, start_deg: f32, end_deg: f32) -> f32 {
    let dx = px - cx;
    let dy = py - cy;
    let mut ang = dy.atan2(dx).to_degrees();
    // Normalize angle into [start_deg, start_deg + 360).
    while ang < start_deg {
        ang += 360.0;
    }
    while ang >= start_deg + 360.0 {
        ang -= 360.0;
    }
    if ang <= end_deg {
        (dx.hypot(dy) - radius).abs()
    } else {
        let s = start_deg.to_radians();
        let e = end_deg.to_radians();
        let d_start = (px - (cx + radius * s.cos())).hypot(py - (cy + radius * s.sin()));
        let d_end = (px - (cx + radius * e.cos())).hypot(py - (cy + radius * e.sin()));
        d_start.min(d_end)
    }
}

/// SDF distance to a single normalized geometric-sans glyph in `[0, 0.68] x [0, 1.0]`.
fn sd_digit_glyph(ch: char, u: f32, v: f32) -> f32 {
    match ch {
        '0' => sd_rounded_box(u - 0.34, v - 0.50, 0.23, 0.41, 0.22).abs(),
        '1' => sd_segment(u, v, 0.38, 0.09, 0.38, 0.91)
            .min(sd_segment(u, v, 0.19, 0.24, 0.38, 0.09))
            .min(sd_segment(u, v, 0.20, 0.91, 0.56, 0.91)),
        '2' => sd_arc(u, v, 0.34, 0.30, 0.21, -165.0, 28.0)
            .min(sd_segment(u, v, 0.525, 0.40, 0.13, 0.90))
            .min(sd_segment(u, v, 0.13, 0.90, 0.56, 0.90)),
        '3' => sd_arc(u, v, 0.33, 0.29, 0.20, -155.0, 90.0)
            .min(sd_arc(u, v, 0.33, 0.70, 0.21, -90.0, 155.0)),
        '4' => sd_segment(u, v, 0.47, 0.09, 0.47, 0.91)
            .min(sd_segment(u, v, 0.47, 0.09, 0.11, 0.64))
            .min(sd_segment(u, v, 0.11, 0.64, 0.58, 0.64)),
        '5' => sd_segment(u, v, 0.16, 0.10, 0.53, 0.10)
            .min(sd_segment(u, v, 0.16, 0.10, 0.14, 0.45))
            .min(sd_arc(u, v, 0.33, 0.67, 0.23, -125.0, 155.0)),
        '6' => sd_arc(u, v, 0.34, 0.68, 0.22, 0.0, 360.0)
            .min(sd_arc(u, v, 0.39, 0.48, 0.27, 180.0, 290.0)),
        '7' => sd_segment(u, v, 0.13, 0.10, 0.56, 0.10)
            .min(sd_segment(u, v, 0.56, 0.10, 0.25, 0.91)),
        '8' => sd_arc(u, v, 0.34, 0.29, 0.19, 0.0, 360.0)
            .min(sd_arc(u, v, 0.34, 0.70, 0.21, 0.0, 360.0)),
        '9' => sd_arc(u, v, 0.34, 0.32, 0.22, 0.0, 360.0)
            .min(sd_arc(u, v, 0.29, 0.52, 0.27, 0.0, 110.0)),
        '+' => sd_segment(u, v, 0.11, 0.50, 0.55, 0.50)
            .min(sd_segment(u, v, 0.33, 0.28, 0.33, 0.72)),
        _ => 10.0,
    }
}

fn draw_count_badge(canvas: &mut RgbaImage, count: usize, cx: f32, cy: f32) {
    let label = if count > 99 {
        "99+".to_string()
    } else {
        count.to_string()
    };
    let chars: Vec<char> = label.chars().collect();
    let glyph_h = 11.5 * PREVIEW_SCALE;
    let glyph_w = glyph_h * 0.68;
    let gap = 1.6 * PREVIEW_SCALE;
    let total_text_w = chars.len() as f32 * glyph_w + (chars.len().saturating_sub(1) as f32) * gap;

    let pill_h = 23.0 * PREVIEW_SCALE;
    let pill_w = (total_text_w + 13.0 * PREVIEW_SCALE).max(pill_h);
    let hx = pill_w * 0.5;
    let hy = pill_h * 0.5;
    let r = hy;
    let ring = 1.6 * PREVIEW_SCALE;

    let cw = canvas.width();
    let ch = canvas.height();
    let pad_x = 6.5 * PREVIEW_SCALE;
    let pad_y = 8.0 * PREVIEW_SCALE;
    let cx = cx.min(cw as f32 - hx - pad_x);
    let min_x = (cx - hx - pad_x).floor().max(0.0) as u32;
    let max_x = (cx + hx + pad_x).ceil().min((cw - 1) as f32) as u32;
    let min_y = (cy - hy - pad_y).floor().max(0.0) as u32;
    let max_y = (cy + hy + pad_y).ceil().min((ch - 1) as f32) as u32;

    // Subtle elevation shadow + crisp white ring + deep charcoal capsule fill.
    for y in min_y..=max_y {
        for x in min_x..=max_x {
            let px = x as f32 + 0.5;
            let py = y as f32 + 0.5;
            let dst = canvas.get_pixel_mut(x, y);

            let sd_sh = sd_rounded_box(px - cx, py - (cy + 1.5 * PREVIEW_SCALE), hx + ring, hy + ring, r + ring);
            if sd_sh < 4.5 * PREVIEW_SCALE {
                let t = (sd_sh.max(0.0) / (2.5 * PREVIEW_SCALE)).min(2.2);
                let a = (0.24 * (-t * t * 1.4).exp() * 255.0).round() as u8;
                if a > 0 {
                    blend_pixel(dst, [0, 0, 0, a]);
                }
            }

            let d_outer = sd_rounded_box(px - cx, py - cy, hx + ring, hy + ring, r + ring);
            let outer_cov = (0.5 - d_outer).clamp(0.0, 1.0);
            if outer_cov > 0.0 {
                blend_pixel(dst, [255, 255, 255, (outer_cov * 245.0).round() as u8]);
            }

            let d_inner = sd_rounded_box(px - cx, py - cy, hx, hy, r);
            let inner_cov = (0.5 - d_inner).clamp(0.0, 1.0);
            if inner_cov > 0.0 {
                blend_pixel(dst, [18, 20, 26, (inner_cov * 255.0).round() as u8]);
            }
        }
    }

    // Anti-aliased geometric-sans white numerals centered inside the capsule.
    let start_x = cx - total_text_w * 0.5;
    let start_y = cy - glyph_h * 0.5;
    let half_stroke = 1.05 * PREVIEW_SCALE;

    for (idx, &digit) in chars.iter().enumerate() {
        let gx = start_x + idx as f32 * (glyph_w + gap);
        let g_min_x = (gx - half_stroke - 2.0).floor().max(0.0) as u32;
        let g_max_x = (gx + glyph_w + half_stroke + 2.0).ceil().min((cw - 1) as f32) as u32;
        let g_min_y = (start_y - half_stroke - 2.0).floor().max(0.0) as u32;
        let g_max_y = (start_y + glyph_h + half_stroke + 2.0).ceil().min((ch - 1) as f32) as u32;

        for y in g_min_y..=g_max_y {
            for x in g_min_x..=g_max_x {
                let u = ((x as f32 + 0.5) - gx) / glyph_h;
                let v = ((y as f32 + 0.5) - start_y) / glyph_h;
                let d_px = sd_digit_glyph(digit, u, v) * glyph_h - half_stroke;
                let a = (0.5 - d_px).clamp(0.0, 1.0);
                if a > 0.0 {
                    blend_pixel(canvas.get_pixel_mut(x, y), [255, 255, 255, (a * 255.0).round() as u8]);
                }
            }
        }
    }
}

pub fn render_single_drag_preview_rgba(item: &PreviewItemInput) -> RgbaImage {
    let media = preview_image(item);
    let (card_w, card_h, radius_pt) = if let Some(img) = &media {
        let (w, h) = fit_single_dimensions(img.width(), img.height(), 114.0);
        (w, h, 10.0)
    } else if item.kind == PreviewKind::Video {
        (
            (110.0 * PREVIEW_SCALE).round() as u32,
            (74.0 * PREVIEW_SCALE).round() as u32,
            10.0,
        )
    } else {
        let side = (86.0 * PREVIEW_SCALE).round() as u32;
        (
            side,
            side,
            if item.kind == PreviewKind::Image {
                13.0
            } else {
                14.0
            },
        )
    };

    let card = render_item_content_card(item, media, card_w, card_h, false);
    let pad = (11.0 * PREVIEW_SCALE).round() as u32;
    let canvas_w = card_w + pad * 2;
    let canvas_h = card_h + pad * 2;
    let mut canvas = RgbaImage::new(canvas_w, canvas_h);

    blit_rounded_card(
        &mut canvas,
        &card,
        CardBlitParams {
            cx: canvas_w as f32 * 0.5,
            cy: canvas_h as f32 * 0.5 - 1.0 * PREVIEW_SCALE,
            angle_deg: 0.0,
            corner_radius: radius_pt * PREVIEW_SCALE,
            shadow_alpha: 0.24,
            shadow_blur: 6.5 * PREVIEW_SCALE,
            shadow_dy: 2.5 * PREVIEW_SCALE,
        },
    );

    canvas
}

pub fn render_clump_drag_preview_rgba(items: &[PreviewItemInput]) -> RgbaImage {
    if items.len() <= 1 {
        return items
            .first()
            .map(render_single_drag_preview_rgba)
            .unwrap_or_else(|| RgbaImage::new(64, 64));
    }

    let canvas_w = (144.0 * PREVIEW_SCALE).round() as u32;
    let canvas_h = (132.0 * PREVIEW_SCALE).round() as u32;
    let mut canvas = RgbaImage::new(canvas_w, canvas_h);

    let shown: Vec<&PreviewItemInput> = items.iter().take(4).collect();
    let card_side = (76.0 * PREVIEW_SCALE).round() as u32;
    let cx = canvas_w as f32 * 0.48;
    let cy = canvas_h as f32 * 0.54;

    // Poses ordered front-to-back (index 0 = frontmost); we draw in reverse so index 0 sits on top.
    let poses: &[(f32, f32, f32)] = match shown.len() {
        2 => &[(-6.0, 4.0, -3.5), (9.0, -4.0, 6.5)],
        3 => &[(0.0, 6.0, 1.5), (-11.0, -2.0, -7.5), (12.0, -6.0, 8.5)],
        _ => &[
            (2.0, 7.0, 2.0),
            (-7.0, 1.0, -4.5),
            (13.0, -5.0, 8.0),
            (-14.0, -7.0, -9.5),
        ],
    };

    for idx in (0..shown.len()).rev() {
        let (dx_pt, dy_pt, angle_deg) = poses[idx];
        let item = shown[idx];
        let card = render_item_content_card(item, preview_image(item), card_side, card_side, true);
        blit_rounded_card(
            &mut canvas,
            &card,
            CardBlitParams {
                cx: cx + dx_pt * PREVIEW_SCALE,
                cy: cy + dy_pt * PREVIEW_SCALE,
                angle_deg,
                corner_radius: 9.0 * PREVIEW_SCALE,
                // Subtle shadow avoids over-darkening when macOS stacks NSDraggingItems.
                shadow_alpha: 0.14,
                shadow_blur: 4.5 * PREVIEW_SCALE,
                shadow_dy: 2.0 * PREVIEW_SCALE,
            },
        );
    }

    draw_count_badge(
        &mut canvas,
        items.len(),
        canvas_w as f32 - 22.0 * PREVIEW_SCALE,
        20.0 * PREVIEW_SCALE,
    );

    canvas
}

#[cfg(any(target_os = "macos", test))]
fn crc32_ieee(bytes: &[u8]) -> u32 {
    let mut crc = 0xffff_ffffu32;
    for &b in bytes {
        crc ^= b as u32;
        for _ in 0..8 {
            let mask = (crc & 1).wrapping_neg();
            crc = (crc >> 1) ^ (0xedb8_8320 & mask);
        }
    }
    !crc
}

/// Inject a standard PNG `pHYs` chunk directly after `IHDR` so macOS `NSImage`
/// scales `@2x` Retina PNGs to exact logical point dimensions during drag.
#[cfg(any(target_os = "macos", test))]
pub fn inject_png_phys_ppm(png_bytes: &[u8], ppm: u32) -> Vec<u8> {
    const PNG_SIG: &[u8; 8] = b"\x89PNG\r\n\x1a\n";
    if png_bytes.len() < 33 || &png_bytes[..8] != PNG_SIG || &png_bytes[12..16] != b"IHDR" {
        return png_bytes.to_vec();
    }
    let ihdr_len = u32::from_be_bytes([png_bytes[8], png_bytes[9], png_bytes[10], png_bytes[11]]) as usize;
    let insert_at = 8 + 4 + 4 + ihdr_len + 4;
    if insert_at > png_bytes.len() {
        return png_bytes.to_vec();
    }

    let mut chunk_body = [0u8; 13];
    chunk_body[0..4].copy_from_slice(b"pHYs");
    chunk_body[4..8].copy_from_slice(&ppm.to_be_bytes());
    chunk_body[8..12].copy_from_slice(&ppm.to_be_bytes());
    chunk_body[12] = 1; // meters
    let crc = crc32_ieee(&chunk_body);

    let mut out = Vec::with_capacity(png_bytes.len() + 21);
    out.extend_from_slice(&png_bytes[..insert_at]);
    out.extend_from_slice(&9u32.to_be_bytes());
    out.extend_from_slice(&chunk_body);
    out.extend_from_slice(&crc.to_be_bytes());
    out.extend_from_slice(&png_bytes[insert_at..]);
    out
}

pub fn encode_preview_png(img: &RgbaImage) -> Result<Vec<u8>, String> {
    let mut buf = Cursor::new(Vec::new());
    DynamicImage::ImageRgba8(img.clone())
        .write_to(&mut buf, ImageFormat::Png)
        .map_err(|e| format!("failed to encode drag preview PNG: {e}"))?;
    let raw = buf.into_inner();
    #[cfg(target_os = "macos")]
    {
        Ok(inject_png_phys_ppm(&raw, MACOS_RETINA_PPM))
    }
    #[cfg(not(target_os = "macos"))]
    {
        Ok(raw)
    }
}

pub fn generate_drag_preview_png(items: &[PreviewItemInput]) -> Result<Vec<u8>, String> {
    if items.is_empty() {
        return Err("cannot render drag preview for zero items".to_string());
    }
    let rgba = if items.len() == 1 {
        render_single_drag_preview_rgba(&items[0])
    } else {
        render_clump_drag_preview_rgba(items)
    };
    encode_preview_png(&rgba)
}

pub fn write_preview_png_atomic(dest: &Path, bytes: &[u8]) -> Result<(), String> {
    if let Some(parent) = dest.parent() {
        std::fs::create_dir_all(parent)
            .map_err(|e| format!("failed to create preview dir '{}': {e}", parent.display()))?;
    }
    static NEXT_WRITER: AtomicU64 = AtomicU64::new(0);
    let nonce = NEXT_WRITER.fetch_add(1, Ordering::Relaxed);
    let tmp = dest.with_extension(format!("png.tmp.{}.{nonce}", std::process::id()));
    if let Err(e) = std::fs::write(&tmp, bytes).and_then(|_| std::fs::rename(&tmp, dest)) {
        let _ = std::fs::remove_file(&tmp);
        return Err(format!("failed to finalize drag preview '{}': {e}", dest.display()));
    }
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;

    fn make_test_photo(w: u32, h: u32, top: [u8; 3], bot: [u8; 3], accent: [u8; 3]) -> RgbaImage {
        let mut img = fill_vertical_gradient(w, h, top, bot);
        let cx = w as f32 * 0.5;
        let cy = h as f32 * 0.52;
        let r = (w.min(h) as f32 * 0.24).max(8.0);
        for y in 0..h {
            for x in 0..w {
                let d = (x as f32 - cx).hypot(y as f32 - cy) - r;
                if d < 1.0 {
                    let a = (0.5 - d).clamp(0.0, 1.0);
                    blend_pixel(
                        img.get_pixel_mut(x, y),
                        [accent[0], accent[1], accent[2], (a * 230.0).round() as u8],
                    );
                }
            }
        }
        img
    }

    #[test]
    fn a_thumbnail_preserves_aspect_without_decoding_the_original() {
        let dir = std::env::temp_dir().join(format!("wzyrm_thumb_only_{}", std::process::id()));
        std::fs::create_dir_all(&dir).unwrap();
        let thumb = dir.join("_thumb.bin");
        let photo = make_test_photo(200, 100, [1, 2, 3], [32, 64, 128], [200, 200, 200]);
        DynamicImage::ImageRgba8(photo)
            .to_rgb8()
            .save_with_format(&thumb, ImageFormat::Jpeg)
            .unwrap();
        let item = PreviewItemInput {
            staged_path: dir.join("unavailable.heic"),
            filename: "unavailable.heic".to_string(),
            kind: PreviewKind::Image,
            thumb_path: Some(thumb),
        };
        let preview = render_single_drag_preview_rgba(&item);
        std::fs::remove_dir_all(dir).unwrap();
        assert!(preview.width() > preview.height());
    }

    #[test]
    fn overlapping_preview_jobs_publish_one_complete_file() {
        let dir = std::env::temp_dir().join(format!("wzyrm_preview_race_{}", std::process::id()));
        let dest = dir.join("preview.png");
        let barrier = std::sync::Barrier::new(8);
        std::thread::scope(|s| {
            for value in 0..8 {
                let (dest, barrier) = (&dest, &barrier);
                s.spawn(move || {
                    let bytes = vec![value; 128 * 1024];
                    barrier.wait();
                    write_preview_png_atomic(dest, &bytes).unwrap();
                });
            }
        });
        let bytes = std::fs::read(&dest).unwrap();
        assert_eq!(bytes.len(), 128 * 1024);
        assert!(bytes.iter().all(|v| *v == bytes[0]));
        assert_eq!(std::fs::read_dir(&dir).unwrap().count(), 1);
        std::fs::remove_dir_all(dir).unwrap();
    }

    #[test]
    fn single_image_preview_preserves_non_square_aspect_and_valid_png() {
        let dir = std::env::temp_dir().join(format!("wzyrm_preview_single_{}", std::process::id()));
        let _ = std::fs::remove_dir_all(&dir);
        std::fs::create_dir_all(&dir).unwrap();

        let photo_path = dir.join("landscape_banner.png");
        let photo = make_test_photo(320, 180, [42, 82, 138], [18, 32, 58], [244, 180, 92]);
        photo.save(&photo_path).unwrap();

        let input = PreviewItemInput {
            staged_path: photo_path,
            filename: "landscape_banner.png".into(),
            kind: PreviewKind::Image,
            thumb_path: None,
        };

        let png = generate_drag_preview_png(&[input]).unwrap();
        assert_eq!(&png[..8], b"\x89PNG\r\n\x1a\n");
        if let Ok(dump_dir) = std::env::var("WZYRM_DRAG_PREVIEW_DUMP_DIR") {
            let _ = std::fs::create_dir_all(&dump_dir);
            let _ = std::fs::write(PathBuf::from(dump_dir).join("drag_preview_single.png"), &png);
        }

        let decoded = image::load_from_memory(&png).unwrap();
        let (pw, ph) = decoded.dimensions();
        assert!(pw > ph, "landscape image must remain wider than tall: {pw}x{ph}");
        let expected_ratio = (114.0 + 22.0) / (114.0 / (320.0 / 180.0) + 22.0);
        let actual_ratio = pw as f32 / ph as f32;
        assert!(
            (actual_ratio - expected_ratio).abs() < 0.08,
            "aspect mismatch: actual={actual_ratio:.3} expected={expected_ratio:.3} ({pw}x{ph})"
        );

        #[cfg(target_os = "macos")]
        {
            // Verify pHYs chunk causes NSImage to report logical ~136pt size instead of giant 272pt.
            let out_file = dir.join("preview.png");
            std::fs::write(&out_file, &png).unwrap();
            objc2::rc::autoreleasepool(|_| {
                use objc2::AnyThread;
                use objc2_app_kit::NSImage;
                use objc2_foundation::NSString;
                let ns_path = NSString::from_str(out_file.to_str().unwrap());
                let ns_img = NSImage::initByReferencingFile(NSImage::alloc(), &ns_path).unwrap();
                let sz = ns_img.size();
                assert!(
                    (sz.width - (pw as f64 / 2.0)).abs() < 2.0,
                    "NSImage logical width={} expected ~{}",
                    sz.width,
                    pw as f64 / 2.0
                );
            });
        }

        let _ = std::fs::remove_dir_all(&dir);
    }

    #[test]
    fn multi_item_clump_preview_renders_valid_non_blank_png() {
        let dir = std::env::temp_dir().join(format!("wzyrm_preview_clump_{}", std::process::id()));
        let _ = std::fs::remove_dir_all(&dir);
        std::fs::create_dir_all(&dir).unwrap();

        let img1 = dir.join("sunset_render.png");
        make_test_photo(240, 180, [218, 96, 68], [58, 30, 74], [250, 214, 128])
            .save(&img1)
            .unwrap();

        let vid_thumb = dir.join("clip_thumb.png");
        make_test_photo(240, 160, [28, 122, 114], [14, 34, 44], [140, 232, 206])
            .save(&vid_thumb)
            .unwrap();
        let vid_file = dir.join("demo_clip.mp4");
        std::fs::write(&vid_file, b"mp4").unwrap();

        let audio_file = dir.join("acid_loop_128bpm.wav");
        std::fs::write(&audio_file, b"RIFF").unwrap();

        let items = vec![
            PreviewItemInput {
                staged_path: img1,
                filename: "sunset_render.png".into(),
                kind: PreviewKind::Image,
                thumb_path: None,
            },
            PreviewItemInput {
                staged_path: vid_file,
                filename: "demo_clip.mp4".into(),
                kind: PreviewKind::Video,
                thumb_path: Some(vid_thumb),
            },
            PreviewItemInput {
                staged_path: audio_file,
                filename: "acid_loop_128bpm.wav".into(),
                kind: PreviewKind::Audio,
                thumb_path: None,
            },
        ];

        let png = generate_drag_preview_png(&items).unwrap();
        assert_eq!(&png[..8], b"\x89PNG\r\n\x1a\n");
        if let Ok(dump_dir) = std::env::var("WZYRM_DRAG_PREVIEW_DUMP_DIR") {
            let _ = std::fs::create_dir_all(&dump_dir);
            let _ = std::fs::write(PathBuf::from(dump_dir).join("drag_preview_clump.png"), &png);
        }

        let decoded = image::load_from_memory(&png).unwrap().to_rgba8();
        let non_blank = decoded.pixels().filter(|p| p[3] > 20).count();
        assert!(non_blank > 5000, "clump preview unexpectedly blank: {non_blank}");

        let _ = std::fs::remove_dir_all(&dir);
    }

    #[test]
    fn count_badge_shadow_fits_inside_the_drag_image() {
        let width = (144.0 * PREVIEW_SCALE) as u32;
        let height = (132.0 * PREVIEW_SCALE) as u32;
        for count in [9, 10, 99, 100] {
            let mut image = RgbaImage::new(width, height);
            let cx = width as f32 - 22.0 * PREVIEW_SCALE;
            draw_count_badge(&mut image, count, cx, 20.0 * PREVIEW_SCALE);
            assert!(
                (0..height).all(|y| image.get_pixel(width - 1, y)[3] == 0),
                "{count}"
            );
            assert!(image.pixels().any(|p| p[3] == 255));
            if let Ok(dir) = std::env::var("WZYRM_DRAG_PREVIEW_DUMP_DIR") {
                std::fs::create_dir_all(&dir).unwrap();
                image
                    .save(PathBuf::from(dir).join(format!("badge_{count}.png")))
                    .unwrap();
            }
        }
    }

    #[test]
    fn infer_preview_kind_uses_explicit_or_extension() {
        assert_eq!(infer_preview_kind(Some("video"), "x.bin"), PreviewKind::Video);
        assert_eq!(infer_preview_kind(None, "photo.webp"), PreviewKind::Image);
        assert_eq!(infer_preview_kind(None, "loop.wav"), PreviewKind::Audio);
        assert_eq!(infer_preview_kind(None, "1.xrns"), PreviewKind::File);
    }
}
