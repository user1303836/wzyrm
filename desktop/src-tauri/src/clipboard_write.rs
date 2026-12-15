use tauri::{Manager, State, WebviewWindow};

use crate::drag::{prepare_drag_files, DragAttachment};
use crate::AppState;

#[tauri::command]
pub async fn copy_attachment_to_clipboard(
    window: WebviewWindow,
    state: State<'_, AppState>,
    hub_url: String,
    token: Option<String>,
    items: Vec<DragAttachment>,
) -> Result<(), String> {
    let bitmap = items.len() == 1 && items[0].kind.as_deref() == Some("image");
    let paths = prepare_drag_files(
        window.app_handle().clone(),
        state,
        hub_url,
        token,
        items,
        Some(false),
    )
    .await?;
    tokio::task::spawn_blocking(move || {
        #[cfg(target_os = "macos")]
        {
            objc2::rc::autoreleasepool(|_| {
                let board = objc2_app_kit::NSPasteboard::generalPasteboard();
                write_pasteboard(&board, &paths, bitmap)
            })
        }
        #[cfg(target_os = "windows")]
        {
            let owner = window.hwnd().map_err(|e| e.to_string())?;
            let (format, data) = if bitmap {
                let image = image::ImageReader::open(&paths[0])
                    .and_then(|reader| reader.with_guessed_format())
                    .map_err(|e| e.to_string())?
                    .decode()
                    .map_err(|e| e.to_string())?;
                (17, dib_v5(image.into_rgba8())) // CF_DIBV5
            } else {
                (15, file_drop(&paths)) // CF_HDROP
            };
            write_windows_clipboard(owner.0, format, &data)
        }
        #[cfg(not(any(target_os = "macos", target_os = "windows")))]
        {
            write_desktop_clipboard(&paths, bitmap)
        }
    })
    .await
    .map_err(|e| e.to_string())??;
    crate::clipboard::record_app_write();
    Ok(())
}

#[tauri::command]
pub async fn copy_png_bytes_to_clipboard(
    _window: WebviewWindow,
    request: tauri::ipc::Request<'_>,
) -> Result<(), String> {
    let png = crate::drag::png_bytes(&request)?;
    write_platform_png(&_window, png)?;
    crate::clipboard::record_app_write();
    Ok(())
}

fn write_platform_png(_window: &WebviewWindow, png: &[u8]) -> Result<(), String> {
    #[cfg(target_os = "macos")]
    {
        objc2::rc::autoreleasepool(|_| {
            write_png(&objc2_app_kit::NSPasteboard::generalPasteboard(), png)
        })
    }
    #[cfg(target_os = "windows")]
    {
        let image = image::load_from_memory_with_format(png, image::ImageFormat::Png)
            .map_err(|e| e.to_string())?;
        let owner = _window.hwnd().map_err(|e| e.to_string())?;
        write_windows_clipboard(owner.0, 17, &dib_v5(image.into_rgba8()))
    }
    #[cfg(not(any(target_os = "macos", target_os = "windows")))]
    {
        write_desktop_bytes("image/png", png)
    }
}

#[tauri::command]
pub async fn copy_text_to_clipboard(_window: WebviewWindow, text: String) -> Result<(), String> {
    if text.is_empty() || text.contains('\0') {
        return Err("Cannot copy empty or binary text".into());
    }
    #[cfg(target_os = "macos")]
    objc2::rc::autoreleasepool(|_| {
        write_text(&objc2_app_kit::NSPasteboard::generalPasteboard(), &text)
    })?;
    #[cfg(target_os = "windows")]
    {
        let owner = _window.hwnd().map_err(|e| e.to_string())?;
        write_windows_clipboard(owner.0, 13, &unicode_text(&text))?;
    }
    #[cfg(not(any(target_os = "macos", target_os = "windows")))]
    write_desktop_bytes("text/plain;charset=utf-8", text.as_bytes())?;
    crate::clipboard::record_app_write();
    Ok(())
}

#[cfg(any(test, target_os = "windows"))]
fn unicode_text(text: &str) -> Vec<u8> {
    text.encode_utf16()
        .chain([0])
        .flat_map(u16::to_le_bytes)
        .collect()
}

#[cfg(target_os = "macos")]
fn write_text(board: &objc2_app_kit::NSPasteboard, text: &str) -> Result<(), String> {
    let value = objc2_foundation::NSString::from_str(text);
    board.clearContents();
    board
        .setString_forType(&value, unsafe { objc2_app_kit::NSPasteboardTypeString })
        .then_some(())
        .ok_or_else(|| "Could not copy text".into())
}

#[cfg(target_os = "macos")]
fn write_png(board: &objc2_app_kit::NSPasteboard, png: &[u8]) -> Result<(), String> {
    let data = objc2_foundation::NSData::with_bytes(png);
    board.clearContents();
    board.setData_forType(Some(&data), unsafe { objc2_app_kit::NSPasteboardTypePNG })
        .then_some(())
        .ok_or_else(|| "Could not copy PNG".into())
}

#[cfg(target_os = "macos")]
fn write_pasteboard(
    board: &objc2_app_kit::NSPasteboard,
    paths: &[String],
    bitmap: bool,
) -> Result<(), String> {
    use objc2::{runtime::ProtocolObject, AnyThread};
    use objc2_app_kit::{
        NSBitmapImageFileType, NSBitmapImageRep, NSImage, NSPasteboardTypePNG,
        NSPasteboardTypeTIFF, NSPasteboardWriting,
    };
    use objc2_foundation::{NSArray, NSDictionary, NSString, NSURL};

    let copied = if bitmap {
        let tiff =
            NSImage::initWithContentsOfFile(NSImage::alloc(), &NSString::from_str(&paths[0]))
                .and_then(|image| image.TIFFRepresentation())
                .ok_or("This image could not be decoded")?;
        let png = NSBitmapImageRep::imageRepWithData(&tiff).and_then(|rep| unsafe {
            rep.representationUsingType_properties(NSBitmapImageFileType::PNG, &NSDictionary::new())
        });
        board.clearContents();
        let tiff_ok = board.setData_forType(Some(&tiff), unsafe { NSPasteboardTypeTIFF });
        let png_ok = png
            .is_some_and(|data| board.setData_forType(Some(&data), unsafe { NSPasteboardTypePNG }));
        tiff_ok || png_ok
    } else {
        let urls: Vec<_> = paths
            .iter()
            .map(|path| {
                let url = NSURL::fileURLWithPath(&NSString::from_str(path));
                ProtocolObject::<dyn NSPasteboardWriting>::from_retained(url)
            })
            .collect();
        board.clearContents();
        board.writeObjects(&NSArray::from_retained_slice(&urls))
    };
    copied
        .then_some(())
        .ok_or_else(|| "Could not write to the clipboard".into())
}

#[cfg(any(target_os = "windows", test))]
fn file_drop(paths: &[String]) -> Vec<u8> {
    // DROPFILES with fWide set, followed by a double-null terminated UTF-16 list.
    let mut bytes = vec![0u8; 20];
    bytes[0] = 20;
    bytes[16] = 1;
    for path in paths {
        bytes.extend(path.encode_utf16().chain([0]).flat_map(u16::to_le_bytes));
    }
    bytes.extend([0, 0]);
    bytes
}

#[cfg(any(target_os = "windows", test))]
pub(crate) fn dib_v5(mut image: image::RgbaImage) -> Vec<u8> {
    // BITMAPV5HEADER with a top-down BGRA pixel array and explicit alpha mask.
    let mut bytes = vec![0u8; 124];
    bytes[0..4].copy_from_slice(&124u32.to_le_bytes());
    bytes[4..8].copy_from_slice(&image.width().to_le_bytes());
    bytes[8..12].copy_from_slice(&(-(image.height() as i32)).to_le_bytes());
    bytes[12] = 1;
    bytes[14] = 32;
    bytes[16] = 3;
    bytes[20..24].copy_from_slice(&(image.len() as u32).to_le_bytes());
    bytes[40..44].copy_from_slice(&0x00ff0000u32.to_le_bytes());
    bytes[44..48].copy_from_slice(&0x0000ff00u32.to_le_bytes());
    bytes[48..52].copy_from_slice(&0x000000ffu32.to_le_bytes());
    bytes[52..56].copy_from_slice(&0xff000000u32.to_le_bytes());
    bytes[56..60].copy_from_slice(&0x73524742u32.to_le_bytes());
    for pixel in image.pixels_mut() {
        pixel.0.swap(0, 2);
    }
    bytes.extend_from_slice(&image);
    bytes
}

#[cfg(target_os = "windows")]
fn write_windows_clipboard(
    owner: windows_sys::Win32::Foundation::HWND,
    format: u32,
    data: &[u8],
) -> Result<(), String> {
    use windows_sys::Win32::Foundation::GlobalFree;
    use windows_sys::Win32::System::DataExchange::{
        CloseClipboard, EmptyClipboard, OpenClipboard, SetClipboardData,
    };
    use windows_sys::Win32::System::Memory::{
        GlobalAlloc, GlobalLock, GlobalUnlock, GMEM_MOVEABLE,
    };

    // Windows takes ownership of the movable block only after SetClipboardData succeeds.
    unsafe {
        let handle = GlobalAlloc(GMEM_MOVEABLE, data.len());
        if handle.is_null() {
            return Err("Could not allocate clipboard memory".into());
        }
        let buffer = GlobalLock(handle);
        if buffer.is_null() {
            GlobalFree(handle);
            return Err("Could not lock clipboard memory".into());
        }
        std::ptr::copy_nonoverlapping(data.as_ptr(), buffer.cast::<u8>(), data.len());
        GlobalUnlock(handle);
        if OpenClipboard(owner) == 0 {
            GlobalFree(handle);
            return Err("The clipboard is busy. Try again.".into());
        }
        let success = EmptyClipboard() != 0 && !SetClipboardData(format, handle).is_null();
        CloseClipboard();
        if !success {
            GlobalFree(handle);
            return Err("Could not write to the clipboard".into());
        }
    }
    Ok(())
}

#[cfg(any(test, not(any(target_os = "macos", target_os = "windows"))))]
fn uri_list(paths: &[String]) -> Result<Vec<u8>, String> {
    let mut output = String::new();
    for path in paths {
        let uri = url::Url::from_file_path(path).map_err(|_| "Invalid clipboard path")?;
        output.push_str(uri.as_str());
        output.push_str("\r\n");
    }
    Ok(output.into_bytes())
}

#[cfg(not(any(target_os = "macos", target_os = "windows")))]
fn write_desktop_clipboard(paths: &[String], bitmap: bool) -> Result<(), String> {
    use std::io::Cursor;

    let (mime, data) = if bitmap {
        let image = image::ImageReader::open(&paths[0])
            .and_then(|reader| reader.with_guessed_format())
            .map_err(|e| e.to_string())?
            .decode()
            .map_err(|e| e.to_string())?;
        let mut png = Cursor::new(Vec::new());
        image
            .write_to(&mut png, image::ImageFormat::Png)
            .map_err(|e| e.to_string())?;
        ("image/png", png.into_inner())
    } else {
        ("text/uri-list", uri_list(paths)?)
    };
    write_desktop_bytes(mime, &data)
}

#[cfg(not(any(target_os = "macos", target_os = "windows")))]
fn write_desktop_bytes(mime: &str, data: &[u8]) -> Result<(), String> {
    use std::io::Write;
    use std::process::{Command, Stdio};
    for (cmd, arguments) in [
        ("wl-copy", &["--type", mime][..]),
        ("xclip", &["-selection", "clipboard", "-t", mime, "-i"][..]),
    ] {
        if cmd == "wl-copy" && std::env::var_os("WAYLAND_DISPLAY").is_none() {
            continue;
        }
        let Ok(mut child) = Command::new(cmd)
            .args(arguments)
            .stdin(Stdio::piped())
            .spawn()
        else {
            continue;
        };
        let sent = child
            .stdin
            .take()
            .is_some_and(|mut input| input.write_all(data).is_ok());
        if child.wait().is_ok_and(|status| status.success()) && sent {
            return Ok(());
        }
    }
    Err("Could not copy. Check that wl-copy or xclip is installed.".into())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn windows_text_is_utf16_with_a_terminator() {
        assert_eq!(unicode_text("é水"), vec![0xe9, 0, 0x34, 0x6c, 0, 0]);
    }

    #[test]
    fn file_drop_preserves_unicode_and_file_boundaries() {
        let bytes = file_drop(&["C:\\Sample beat.wav".into(), "C:\\café.pdf".into()]);
        assert_eq!(bytes[0], 20);
        assert_eq!(bytes[16], 1);
        let expected: Vec<_> = "C:\\Sample beat.wav\0C:\\café.pdf\0\0"
            .encode_utf16()
            .flat_map(u16::to_le_bytes)
            .collect();
        assert_eq!(bytes[20..], expected);
    }

    #[test]
    fn dib_preserves_alpha_and_row_order() {
        let image = image::RgbaImage::from_raw(1, 2, vec![1, 2, 3, 4, 5, 6, 7, 8]).unwrap();
        let bytes = dib_v5(image);
        assert_eq!(bytes[8..12], (-2i32).to_le_bytes());
        assert_eq!(bytes[124..], [3, 2, 1, 4, 7, 6, 5, 8]);
    }

    #[test]
    fn uri_list_escapes_special_characters() {
        let root = if cfg!(windows) { "C:" } else { "" };
        let paths = [format!("{root}/a b.wav"), format!("{root}/x#y.pdf")];
        let expected = format!("file://{root}/a%20b.wav\r\nfile://{root}/x%23y.pdf\r\n");
        assert_eq!(uri_list(&paths).unwrap(), expected.as_bytes());
    }

    #[cfg(target_os = "macos")]
    #[test]
    fn private_pasteboard_contains_pixels_or_file_urls() {
        use objc2_app_kit::{
            NSPasteboard, NSPasteboardTypeFileURL, NSPasteboardTypePNG, NSPasteboardTypeTIFF,
        };
        let board = NSPasteboard::pasteboardWithUniqueName();
        write_text(&board, "Cross-device café").unwrap();
        let text = board
            .stringForType(unsafe { objc2_app_kit::NSPasteboardTypeString })
            .unwrap();
        assert_eq!(text.to_string(), "Cross-device café");
        let bytes = include_bytes!("../icons/32x32.png");
        write_png(&board, bytes).unwrap();
        let png = board.dataForType(unsafe { NSPasteboardTypePNG }).unwrap();
        assert_eq!(png.to_vec(), bytes);
        let path = concat!(env!("CARGO_MANIFEST_DIR"), "/icons/32x32.png").to_string();
        write_pasteboard(&board, std::slice::from_ref(&path), true).unwrap();
        assert!(board.dataForType(unsafe { NSPasteboardTypePNG }).is_some());
        assert!(board.dataForType(unsafe { NSPasteboardTypeTIFF }).is_some());
        let other = concat!(env!("CARGO_MANIFEST_DIR"), "/icons/128x128.png").to_string();
        write_pasteboard(&board, &[path, other], false).unwrap();
        assert!(board
            .types()
            .unwrap()
            .containsObject(unsafe { NSPasteboardTypeFileURL }));
        assert_eq!(board.pasteboardItems().unwrap().len(), 2);
        board.clearContents();
    }
}
