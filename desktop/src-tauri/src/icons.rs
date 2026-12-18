use std::collections::HashMap;
use std::path::{Path, PathBuf};
use std::sync::Mutex;

use tauri::State;

use crate::drag::resolve_existing_local_path;
use crate::AppState;

#[cfg(target_os = "windows")]
mod windows;

#[cfg(any(target_os = "macos", test))]
const DOCK_ICON_PNG: &[u8] = include_bytes!("../icons/icon.png");

#[cfg(target_os = "macos")]
fn dock_icon() -> Option<objc2::rc::Retained<objc2_app_kit::NSImage>> {
    use objc2::AnyThread;
    use objc2_app_kit::NSImage;
    use objc2_foundation::NSData;

    NSImage::initWithData(NSImage::alloc(), &NSData::with_bytes(DOCK_ICON_PNG))
}

// A standalone executable has no app bundle for Dock and Cmd+Tab to read.
#[cfg(target_os = "macos")]
pub(crate) fn set_dock_icon() {
    let mtm = objc2::MainThreadMarker::new().expect("Tauri setup runs on the main thread");
    if let Some(icon) = dock_icon() {
        let app = objc2_app_kit::NSApplication::sharedApplication(mtm);
        // SAFETY: The setter requires a non-nil image on the main thread.
        unsafe { app.setApplicationIconImage(Some(&icon)) };
    }
}

const MAX_ICON_CACHE_ENTRIES: usize = 512;
const MAX_ICON_PNG_BYTES: usize = 56 * 1024;

pub struct FileIconCache {
    entries: Mutex<HashMap<String, Option<String>>>,
}

impl Default for FileIconCache {
    fn default() -> Self {
        Self::new()
    }
}

impl FileIconCache {
    pub fn new() -> Self {
        Self {
            entries: Mutex::new(HashMap::new()),
        }
    }

    pub fn get(&self, key: &str) -> Option<Option<String>> {
        self.entries.lock().ok()?.get(key).cloned()
    }

    pub fn insert(&self, key: String, value: Option<String>) {
        if let Ok(mut guard) = self.entries.lock() {
            if guard.len() >= MAX_ICON_CACHE_ENTRIES && !guard.contains_key(&key) {
                guard.clear();
            }
            guard.insert(key, value);
        }
    }
}

pub fn sanitize_extension(raw: &str) -> Option<String> {
    let trimmed = raw.trim().trim_start_matches('.');
    if trimmed.is_empty() || trimmed.len() > 16 {
        return None;
    }
    if !trimmed.bytes().all(|b| b.is_ascii_alphanumeric()) {
        return None;
    }
    Some(trimmed.to_ascii_lowercase())
}

// Prefer direct file icon lookup only for real non-symlink files whose extension matches;
// symlinks in views/ and extensionless hashes in blobs/ should resolve via file-type extension.
pub fn should_use_local_path_for_icon(local_path: &Path, safe_ext: Option<&str>) -> bool {
    let Ok(meta) = std::fs::symlink_metadata(local_path) else {
        return false;
    };
    if meta.file_type().is_symlink() || !meta.is_file() {
        return false;
    }
    match safe_ext {
        Some(ext) => local_path
            .extension()
            .and_then(|e| e.to_str())
            .map(|e| e.eq_ignore_ascii_case(ext))
            .unwrap_or(false),
        None => true,
    }
}

pub fn encode_base64(input: &[u8]) -> String {
    const TABLE: &[u8; 64] = b"ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/";
    let mut out = String::with_capacity(input.len().div_ceil(3) * 4);
    let mut chunks = input.chunks_exact(3);
    for c in &mut chunks {
        let n = ((c[0] as u32) << 16) | ((c[1] as u32) << 8) | (c[2] as u32);
        out.push(TABLE[((n >> 18) & 0x3f) as usize] as char);
        out.push(TABLE[((n >> 12) & 0x3f) as usize] as char);
        out.push(TABLE[((n >> 6) & 0x3f) as usize] as char);
        out.push(TABLE[(n & 0x3f) as usize] as char);
    }
    match chunks.remainder() {
        [a] => {
            let n = (*a as u32) << 16;
            out.push(TABLE[((n >> 18) & 0x3f) as usize] as char);
            out.push(TABLE[((n >> 12) & 0x3f) as usize] as char);
            out.push('=');
            out.push('=');
        }
        [a, b] => {
            let n = ((*a as u32) << 16) | ((*b as u32) << 8);
            out.push(TABLE[((n >> 18) & 0x3f) as usize] as char);
            out.push(TABLE[((n >> 12) & 0x3f) as usize] as char);
            out.push(TABLE[((n >> 6) & 0x3f) as usize] as char);
            out.push('=');
        }
        _ => {}
    }
    out
}

#[cfg(target_os = "macos")]
pub(crate) fn render_nsimage_rect_to_png(
    image: &objc2_app_kit::NSImage,
    width: usize,
    height: usize,
) -> Option<Vec<u8>> {
    use objc2::AnyThread;
    use objc2_app_kit::{
        NSBitmapImageFileType, NSBitmapImageRep, NSCalibratedRGBColorSpace, NSGraphicsContext,
        NSImageInterpolation,
    };
    use objc2_foundation::{NSDictionary, NSPoint, NSRect, NSSize};

    let rep = unsafe {
        NSBitmapImageRep::initWithBitmapDataPlanes_pixelsWide_pixelsHigh_bitsPerSample_samplesPerPixel_hasAlpha_isPlanar_colorSpaceName_bytesPerRow_bitsPerPixel(
            NSBitmapImageRep::alloc(),
            std::ptr::null_mut(),
            width as isize,
            height as isize,
            8,
            4,
            true,
            false,
            NSCalibratedRGBColorSpace,
            0,
            0,
        )
    }?;

    let ctx = NSGraphicsContext::graphicsContextWithBitmapImageRep(&rep)?;
    let pt_size = NSSize::new(width as f64, height as f64);
    let rect = NSRect::new(NSPoint::new(0.0, 0.0), pt_size);

    NSGraphicsContext::saveGraphicsState_class();
    NSGraphicsContext::setCurrentContext(Some(&ctx));
    ctx.setImageInterpolation(NSImageInterpolation::High);
    image.setSize(pt_size);
    image.drawInRect(rect);
    ctx.flushGraphics();
    NSGraphicsContext::restoreGraphicsState_class();

    let props = NSDictionary::new();
    let png_data =
        unsafe { rep.representationUsingType_properties(NSBitmapImageFileType::PNG, &props) }?;
    let bytes = png_data.to_vec();
    if bytes.len() >= 8 && &bytes[..8] == b"\x89PNG\r\n\x1a\n" {
        Some(bytes)
    } else {
        None
    }
}

#[cfg(target_os = "macos")]
fn render_nsimage_to_png(image: &objc2_app_kit::NSImage, px: usize) -> Option<Vec<u8>> {
    render_nsimage_rect_to_png(image, px, px)
}

#[cfg(target_os = "macos")]
pub fn extract_file_type_icon_png(
    extension: Option<&str>,
    local_path: Option<&Path>,
) -> Option<Vec<u8>> {
    use objc2_app_kit::NSWorkspace;
    use objc2_foundation::NSString;
    use objc2_uniform_type_identifiers::UTType;
    use std::sync::OnceLock;

    static GENERIC: OnceLock<Option<image::RgbaImage>> = OnceLock::new();

    objc2::rc::autoreleasepool(|_| {
        let ext = extension.or_else(|| local_path?.extension()?.to_str())?;
        let ty = UTType::typeWithFilenameExtension(&NSString::from_str(ext))?;
        if ty.isDynamic() || !ty.isDeclared() {
            return None;
        }
        let ws = NSWorkspace::sharedWorkspace();
        if ws.URLForApplicationToOpenContentType(&ty).is_none()
            && ws.URLsForApplicationsToOpenContentType(&ty).is_empty()
        {
            return None;
        }
        let generic = GENERIC
            .get_or_init(|| {
                let data = UTType::typeWithIdentifier(&NSString::from_str("public.data"))?;
                let png = render_nsimage_to_png(&ws.iconForContentType(&data), 128)?;
                Some(image::load_from_memory(&png).ok()?.into_rgba8())
            })
            .as_ref()?;
        let image = local_path
            .and_then(Path::to_str)
            .map(|path| ws.iconForFile(&NSString::from_str(path)))
            .unwrap_or_else(|| ws.iconForContentType(&ty));
        let png = render_nsimage_to_png(&image, 128)?;
        if &image::load_from_memory(&png).ok()?.into_rgba8() == generic {
            return None;
        }
        if png.len() <= MAX_ICON_PNG_BYTES {
            return Some(png);
        }
        render_nsimage_to_png(&image, 64).filter(|png| png.len() <= MAX_ICON_PNG_BYTES)
    })
}

#[cfg(target_os = "linux")]
fn extract_file_type_icon_png(extension: Option<&str>, _: Option<&Path>) -> Option<Vec<u8>> {
    use gtk::{gio, prelude::IconThemeExt, IconLookupFlags, IconTheme};

    let (ty, uncertain) = gio::content_type_guess(Some(format!("file.{}", extension?)), &[]);
    if uncertain || gio::content_type_is_unknown(&ty) || !gtk::is_initialized_main_thread() {
        return None;
    }
    gio::AppInfo::default_for_type(&ty, false)?;
    let theme = IconTheme::default()?;
    let load = |name: &str| {
        theme
            .load_icon(name, 96, IconLookupFlags::FORCE_SIZE)
            .ok()??
            .save_to_bufferv("png", &[])
            .ok()
    };
    let png = load(&ty.replace('/', "-"))?;
    let generic = gio::content_type_get_generic_icon_name(&ty);
    for name in [
        generic.as_deref(),
        Some("application-octet-stream"),
        Some("text-x-generic"),
    ]
    .into_iter()
    .flatten()
    {
        if load(name).as_ref() == Some(&png) {
            return None;
        }
    }
    Some(png)
}

#[cfg(target_os = "windows")]
fn extract_file_type_icon_png(extension: Option<&str>, _: Option<&Path>) -> Option<Vec<u8>> {
    windows::registered_icon(extension?)
}

fn extract_file_type_icon_data_url(
    extension: Option<&str>,
    local_path: Option<&Path>,
) -> Option<String> {
    #[cfg(any(target_os = "macos", target_os = "windows", target_os = "linux"))]
    {
        let png = extract_file_type_icon_png(extension, local_path)?;
        (png.len() <= MAX_ICON_PNG_BYTES)
            .then(|| format!("data:image/png;base64,{}", encode_base64(&png)))
    }
    #[cfg(not(any(target_os = "macos", target_os = "windows", target_os = "linux")))]
    {
        let _ = (extension, local_path);
        None
    }
}

#[tauri::command]
pub async fn get_file_type_icon(
    state: State<'_, AppState>,
    extension: String,
    local_path: Option<String>,
) -> Result<Option<String>, String> {
    let safe_ext = sanitize_extension(&extension);
    let usable_local: Option<PathBuf> = resolve_existing_local_path(local_path.as_deref())
        .filter(|p| should_use_local_path_for_icon(p, safe_ext.as_deref()));

    let cache_key = if let Some(ref p) = usable_local {
        format!("path:{}", p.to_string_lossy())
    } else if let Some(ref ext) = safe_ext {
        format!("ext:{ext}")
    } else {
        return Ok(None);
    };

    if let Some(cached) = state.icons.get(&cache_key) {
        return Ok(cached);
    }

    let extract =
        move || extract_file_type_icon_data_url(safe_ext.as_deref(), usable_local.as_deref());
    #[cfg(not(target_os = "linux"))]
    let result = tokio::task::spawn_blocking(extract)
        .await
        .map_err(|e| format!("failed to extract file-type icon: {e}"))?;
    #[cfg(target_os = "linux")]
    let result = {
        let (send, receive) = tokio::sync::oneshot::channel();
        gtk::glib::MainContext::default().invoke(move || {
            let _ = send.send(extract());
        });
        receive.await.map_err(|e| e.to_string())?
    };

    state.icons.insert(cache_key, result.clone());
    Ok(result)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn windows_inherit_a_high_resolution_app_icon() {
        let context = crate::app_context();
        let icon = context.default_window_icon().expect("default window icon");
        assert_eq!(icon.width(), icon.height());
        assert!(icon.width() >= 256);
        let windows_icon = tauri::include_image!("icons/icon.ico");
        assert!(icon.rgba() == windows_icon.rgba());
    }

    #[test]
    fn dock_png_has_an_inset_white_tile_and_colored_mark() {
        let icon = image::load_from_memory(DOCK_ICON_PNG).unwrap().into_rgba8();
        let size = icon.width();
        assert_eq!(size, icon.height());
        assert!(size >= 512);
        let margin = size * 8 / 100;
        for (x, y, pixel) in icon.enumerate_pixels() {
            if x < margin || y < margin || x >= size - margin || y >= size - margin {
                assert_eq!(pixel[3], 0, "unexpected Dock pixel at ({x}, {y})");
            }
        }
        assert_eq!(icon.get_pixel(size / 2, size / 8).0, [255; 4]);
        assert!(icon.pixels().any(|p| {
            let [r, g, b, a] = p.0;
            a == 255 && r < 48 && g < 48 && b < 64
        }));
        assert!(icon.pixels().any(|p| {
            let [r, g, b, a] = p.0;
            a == 255 && r < 64 && g < 128 && b > 192
        }));
        assert!(icon.pixels().any(|p| {
            let [r, g, b, a] = p.0;
            a == 255 && r > 192 && g < 96 && b < 64
        }));
    }

    #[cfg(target_os = "macos")]
    #[test]
    fn macos_appkit_decodes_dock_icon() {
        let icon = dock_icon().expect("AppKit must decode the embedded Dock PNG");
        assert!(icon.isValid());
        assert!(icon.size().width >= 512.0);
    }

    fn decode_base64(input: &str) -> Vec<u8> {
        let mut out = Vec::new();
        let bytes = input.as_bytes();
        let val = |b: u8| -> Option<u8> {
            match b {
                b'A'..=b'Z' => Some(b - b'A'),
                b'a'..=b'z' => Some(b - b'a' + 26),
                b'0'..=b'9' => Some(b - b'0' + 52),
                b'+' => Some(62),
                b'/' => Some(63),
                _ => None,
            }
        };
        for chunk in bytes.chunks_exact(4) {
            let a = val(chunk[0]).unwrap();
            let b = val(chunk[1]).unwrap();
            out.push((a << 2) | (b >> 4));
            if chunk[2] != b'=' {
                let c = val(chunk[2]).unwrap();
                out.push((b << 4) | (c >> 2));
                if chunk[3] != b'=' {
                    let d = val(chunk[3]).unwrap();
                    out.push((c << 6) | d);
                }
            }
        }
        out
    }

    #[test]
    fn sanitize_extension_accepts_alnum_and_rejects_traversal() {
        assert_eq!(sanitize_extension("xrns").as_deref(), Some("xrns"));
        assert_eq!(sanitize_extension(".ALS").as_deref(), Some("als"));
        assert_eq!(sanitize_extension("  .Mp3 ").as_deref(), Some("mp3"));
        assert_eq!(sanitize_extension(""), None);
        assert_eq!(sanitize_extension("..."), None);
        assert_eq!(sanitize_extension("../etc"), None);
        assert_eq!(sanitize_extension("a/b"), None);
        assert_eq!(sanitize_extension("a\\b"), None);
        assert_eq!(sanitize_extension("tar.gz"), None);
        assert_eq!(sanitize_extension("abcdefghijklmnopq"), None);
    }

    #[test]
    fn encode_base64_matches_rfc4648_vectors() {
        assert_eq!(encode_base64(b""), "");
        assert_eq!(encode_base64(b"f"), "Zg==");
        assert_eq!(encode_base64(b"fo"), "Zm8=");
        assert_eq!(encode_base64(b"foo"), "Zm9v");
        assert_eq!(encode_base64(b"foobar"), "Zm9vYmFy");
        let sig = b"\x89PNG\r\n\x1a\n";
        assert_eq!(decode_base64(&encode_base64(sig)), sig);
    }

    #[test]
    fn file_icon_cache_stores_hits_and_negative_results() {
        let cache = FileIconCache::new();
        assert_eq!(cache.get("ext:xrns"), None);
        cache.insert("ext:xrns".into(), Some("data:image/png;base64,AAAA".into()));
        assert_eq!(
            cache.get("ext:xrns"),
            Some(Some("data:image/png;base64,AAAA".into()))
        );
        cache.insert("ext:unknown".into(), None);
        assert_eq!(cache.get("ext:unknown"), Some(None));
    }

    #[test]
    fn should_use_local_path_skips_symlinks_and_extensionless_blobs() {
        let dir =
            std::env::temp_dir().join(format!("wzyrm_icon_local_test_{}", std::process::id()));
        let _ = std::fs::remove_dir_all(&dir);
        std::fs::create_dir_all(&dir).unwrap();

        let real_xrns = dir.join("song.xrns");
        let blob_hash = dir.join("9f8e7d6c5b4a");
        std::fs::write(&real_xrns, b"xrns").unwrap();
        std::fs::write(&blob_hash, b"blob").unwrap();

        assert!(should_use_local_path_for_icon(&real_xrns, Some("xrns")));
        assert!(!should_use_local_path_for_icon(&blob_hash, Some("xrns")));

        #[cfg(unix)]
        {
            let view_link = dir.join("2026-12-13_song.xrns");
            std::os::unix::fs::symlink(&blob_hash, &view_link).unwrap();
            assert!(!should_use_local_path_for_icon(&view_link, Some("xrns")));
        }

        let _ = std::fs::remove_dir_all(&dir);
    }

    #[cfg(target_os = "macos")]
    #[test]
    fn macos_nsworkspace_extracts_valid_png_icons_for_pdf_and_txt() {
        for ext in ["pdf", "txt"] {
            let data_url = extract_file_type_icon_data_url(Some(ext), None)
                .unwrap_or_else(|| panic!("expected icon for {ext}"));
            let b64 = data_url
                .strip_prefix("data:image/png;base64,")
                .expect("must have png data URL prefix");
            let png = decode_base64(b64);
            assert!(
                png.len() > 64,
                "{ext} png unexpectedly small: {}",
                png.len()
            );
            assert!(
                png.len() <= 64 * 1024,
                "{ext} png exceeds 64KB backend upload cap: {}",
                png.len()
            );
            assert_eq!(&png[..8], b"\x89PNG\r\n\x1a\n");
        }
    }

    #[test]
    fn unregistered_types_do_not_publish_a_generic_document() {
        for ext in ["wzyrm_unregistered_xyz123", "wzyrmxyz12345"] {
            assert!(extract_file_type_icon_data_url(Some(ext), None).is_none());
            let file =
                std::env::temp_dir().join(format!("wzyrm-icon-{}.{ext}", std::process::id()));
            std::fs::write(&file, b"").unwrap();
            let icon = extract_file_type_icon_data_url(Some(ext), Some(&file));
            std::fs::remove_file(file).unwrap();
            assert!(icon.is_none());
        }
    }
}
