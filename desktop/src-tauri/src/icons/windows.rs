use std::mem::{size_of, zeroed};
use std::ptr::{null, null_mut};

use windows_sys::Win32::Graphics::Gdi::{
    CreateCompatibleDC, DeleteDC, DeleteObject, GetDIBits, GetObjectW, BITMAP, BITMAPINFO,
    BITMAPINFOHEADER, BI_RGB, DIB_RGB_COLORS, HBITMAP,
};
use windows_sys::Win32::Storage::FileSystem::FILE_ATTRIBUTE_NORMAL;
use windows_sys::Win32::System::Com::{CoInitializeEx, CoUninitialize, COINIT_APARTMENTTHREADED};
use windows_sys::Win32::UI::Shell::{
    AssocQueryStringW, SHGetFileInfoW, ASSOCF_INIT_IGNOREUNKNOWN, ASSOCSTR_DEFAULTICON,
    SHFILEINFOW, SHGFI_ICON, SHGFI_SYSICONINDEX, SHGFI_USEFILEATTRIBUTES,
};
use windows_sys::Win32::UI::WindowsAndMessaging::{DestroyIcon, GetIconInfo, ICONINFO};

fn shell_info(extension: &str, flags: u32) -> Option<SHFILEINFOW> {
    let name: Vec<_> = format!("file.{extension}\0").encode_utf16().collect();
    unsafe {
        let mut info = zeroed();
        let ok = SHGetFileInfoW(
            name.as_ptr(),
            FILE_ATTRIBUTE_NORMAL,
            &mut info,
            size_of::<SHFILEINFOW>() as u32,
            SHGFI_USEFILEATTRIBUTES | SHGFI_SYSICONINDEX | flags,
        );
        (ok != 0).then_some(info)
    }
}

pub(super) fn registered_icon(extension: &str) -> Option<Vec<u8>> {
    let ext: Vec<_> = format!(".{extension}\0").encode_utf16().collect();
    unsafe {
        let mut source = [0u16; 1024];
        let mut len = source.len() as u32;
        if AssocQueryStringW(
            ASSOCF_INIT_IGNOREUNKNOWN,
            ASSOCSTR_DEFAULTICON,
            ext.as_ptr(),
            null(),
            source.as_mut_ptr(),
            &mut len,
        ) != 0
            || source[0] == 0
        {
            return None;
        }
        let initialized = CoInitializeEx(null(), COINIT_APARTMENTTHREADED as u32) >= 0;
        let result = read_icon(extension);
        if initialized {
            CoUninitialize();
        }
        result
    }
}

fn read_icon(extension: &str) -> Option<Vec<u8>> {
    let generic = shell_info("wzyrm_unregistered_xyz123", 0)?;
    let info = shell_info(extension, SHGFI_ICON)?;
    unsafe {
        let mut icon: ICONINFO = zeroed();
        let valid = info.iIcon != generic.iIcon && GetIconInfo(info.hIcon, &mut icon) != 0;
        DestroyIcon(info.hIcon);
        if !valid {
            return None;
        }
        let result = bitmap_png(icon.hbmColor);
        DeleteObject(icon.hbmColor);
        DeleteObject(icon.hbmMask);
        result
    }
}

fn bitmap_png(bitmap: HBITMAP) -> Option<Vec<u8>> {
    let mut bm: BITMAP = unsafe { zeroed() };
    let size = size_of::<BITMAP>() as i32;
    if unsafe { GetObjectW(bitmap, size, (&mut bm as *mut BITMAP).cast()) } != size
        || !(1..=256).contains(&bm.bmWidth)
        || !(1..=256).contains(&bm.bmHeight)
    {
        return None;
    }
    let mut pixels = image::RgbaImage::new(bm.bmWidth as u32, bm.bmHeight as u32);
    unsafe {
        let mut info: BITMAPINFO = zeroed();
        info.bmiHeader.biSize = size_of::<BITMAPINFOHEADER>() as u32;
        info.bmiHeader.biWidth = bm.bmWidth;
        info.bmiHeader.biHeight = -bm.bmHeight;
        info.bmiHeader.biPlanes = 1;
        info.bmiHeader.biBitCount = 32;
        info.bmiHeader.biCompression = BI_RGB;
        let dc = CreateCompatibleDC(null_mut());
        if dc.is_null() {
            return None;
        }
        let lines = GetDIBits(
            dc,
            bitmap,
            0,
            pixels.height(),
            pixels.as_mut_ptr().cast(),
            &mut info,
            DIB_RGB_COLORS,
        );
        DeleteDC(dc);
        if lines != bm.bmHeight {
            return None;
        }
    }
    if !pixels.pixels().any(|p| p[3] != 0) {
        return None;
    }
    for pixel in pixels.pixels_mut() {
        pixel.0.swap(0, 2);
        let alpha = u16::from(pixel[3]);
        if (1..255).contains(&alpha) {
            for channel in &mut pixel.0[..3] {
                *channel = (u16::from(*channel) * 255 / alpha).min(255) as u8;
            }
        }
    }
    let mut out = std::io::Cursor::new(Vec::new());
    pixels.write_to(&mut out, image::ImageFormat::Png).ok()?;
    Some(out.into_inner())
}
