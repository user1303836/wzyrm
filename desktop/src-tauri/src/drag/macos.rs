use std::cell::Cell;
use std::path::PathBuf;
use std::ptr::NonNull;
use std::sync::atomic::{AtomicU64, Ordering};

use block2::RcBlock;
use objc2::{
    define_class, msg_send,
    rc::Retained,
    runtime::{AnyObject, NSObject, NSObjectProtocol, ProtocolObject},
    AnyThread, DefinedClass, MainThreadMarker, MainThreadOnly, Message,
};
use objc2_app_kit::{
    NSDragOperation, NSDraggingContext, NSDraggingItem, NSDraggingSession, NSDraggingSource,
    NSEvent, NSEventMask, NSEventType, NSImage, NSView, NSWindow,
};
use objc2_foundation::{NSData, NSMutableArray, NSPoint, NSProcessInfo, NSRect, NSURL};

use super::{primary_pressed, FALLBACK_DRAG_ICON_PNG};

// currentEvent may already be a scroll, modifier change or IPC wakeup by the time
// the original arrives. Keep the actual mouse-down on the AppKit thread.
thread_local! {
    static DOWN: Cell<Option<Retained<NSEvent>>> = const { Cell::new(None) };
}
static PRESS_GENERATION: AtomicU64 = AtomicU64::new(0);
pub(super) const RELEASED: &str = "File staged — drag again to export.";

pub(super) fn press_generation() -> u64 {
    PRESS_GENERATION.load(Ordering::Acquire)
}

pub(super) fn track_mouse(event: &NSEvent) {
    match event.r#type() {
        NSEventType::LeftMouseDown => DOWN.set(Some(event.retain())),
        NSEventType::LeftMouseUp => DOWN.set(None),
        _ => return,
    }
    PRESS_GENERATION.fetch_add(1, Ordering::Release);
}

pub(crate) struct MouseMonitor(Retained<AnyObject>);

impl Drop for MouseMonitor {
    fn drop(&mut self) {
        // SAFETY: this is the token returned by addLocalMonitor below.
        unsafe { NSEvent::removeMonitor(&self.0) };
        DOWN.take();
    }
}

pub(crate) fn monitor_presses() -> Option<MouseMonitor> {
    let handler = RcBlock::new(|event: NonNull<NSEvent>| {
        // SAFETY: AppKit supplies a live event and receives the same pointer back.
        track_mouse(unsafe { event.as_ref() });
        event.as_ptr()
    });
    unsafe {
        NSEvent::addLocalMonitorForEventsMatchingMask_handler(
            NSEventMask::LeftMouseDown | NSEventMask::LeftMouseUp,
            &handler,
        )
    }
    .map(MouseMonitor)
}

type Completion = Box<dyn Fn(bool)>;

pub(super) fn drag_operation_accepted(operation: NSDragOperation) -> bool {
    operation != NSDragOperation::None
}

define_class!(
    #[unsafe(super(NSObject))]
    #[thread_kind = MainThreadOnly]
    #[name = "WzyrmFileDragSource"]
    #[ivars = Completion]
    struct FileDragSource;

    unsafe impl NSObjectProtocol for FileDragSource {}
    unsafe impl NSDraggingSource for FileDragSource {
        #[unsafe(method(draggingSession:sourceOperationMaskForDraggingContext:))]
        fn operation(&self, _: &NSDraggingSession, _: NSDraggingContext) -> NSDragOperation {
            NSDragOperation::Copy
        }

        #[unsafe(method(draggingSession:endedAtPoint:operation:))]
        fn ended(&self, _: &NSDraggingSession, _: NSPoint, operation: NSDragOperation) {
            self.ivars()(drag_operation_accepted(operation));
        }
    }
);

fn drag_image(bytes: Vec<u8>) -> Option<Retained<NSImage>> {
    let image = NSImage::initWithData(NSImage::alloc(), &NSData::from_vec(bytes))?;
    let size = image.size();
    (image.isValid() && size.width > 0.0 && size.height > 0.0).then_some(image)
}

fn begin(
    view: &NSView,
    event: &NSEvent,
    source: &FileDragSource,
    paths: &[PathBuf],
    image: &NSImage,
) -> Result<bool, String> {
    let point = view.convertPoint_fromView(event.locationInWindow(), None);
    let size = image.size();
    let origin = NSPoint::new(point.x - size.width / 2.0, point.y - size.height / 2.0);
    let items = NSMutableArray::<NSDraggingItem>::new();
    for path in paths {
        let url = NSURL::from_file_path(path).ok_or("Cannot drag this file path.")?;
        let item = NSDraggingItem::initWithPasteboardWriter(
            NSDraggingItem::alloc(),
            &ProtocolObject::from_retained(url),
        );
        // SAFETY: AppKit accepts an NSImage as the contents for this frame.
        unsafe { item.setDraggingFrame_contents(NSRect::new(origin, size), Some(image)) };
        items.addObject(&item);
    }
    let source = ProtocolObject::<dyn NSDraggingSource>::from_ref(source);
    // AppKit documents nil on rejection despite the non-null SDK annotation.
    // Calling the generated binding here panics on exactly that result.
    let session: Option<Retained<NSDraggingSession>> = unsafe {
        msg_send![view, beginDraggingSessionWithItems: &*items, event: event, source: source]
    };
    Ok(session.is_some())
}

pub(super) fn begin_session(
    press: u64,
    window_number: isize,
    mut held: impl FnMut() -> bool,
    mut attempt: impl FnMut(Option<&NSEvent>) -> Result<bool, String>,
) -> Result<(), String> {
    if press != press_generation() {
        return Err(RELEASED.into());
    }
    let down = DOWN.take();
    // An unavailable monitor can use a synthetic event. A recorded release cannot.
    if press != 0 && down.is_none() {
        return Err(RELEASED.into());
    }
    if down
        .as_ref()
        .is_some_and(|event| event.windowNumber() != window_number)
    {
        DOWN.set(down);
        return Err("Drag cancelled. The source window changed.".into());
    }
    let mut start = |event| {
        if press != press_generation() || !held() {
            return Err(RELEASED.into());
        }
        attempt(event)
    };
    if let Some(event) = down.as_deref() {
        if start(Some(event))? {
            return Ok(());
        }
    }
    // Rebuild the dragging items once if AppKit rejected the original event.
    if start(None)? {
        Ok(())
    } else {
        Err("macOS could not start the drag. Drag again to export.".into())
    }
}

pub(super) fn start(
    window: &tauri::WebviewWindow,
    press: u64,
    paths: &[PathBuf],
    preview: Vec<u8>,
    finished: impl Fn(bool) + 'static,
) -> Result<(), String> {
    let mtm = MainThreadMarker::new().ok_or("Drag requires the main thread.")?;
    let ptr = window.ns_window().map_err(|err| err.to_string())?;
    // SAFETY: Tauri owns this NSWindow and we are on its main thread.
    let window =
        unsafe { Retained::retain(ptr.cast::<NSWindow>()) }.ok_or("The drag window closed.")?;
    let view = window.contentView().ok_or("The drag view closed.")?;
    if !window.isVisible() || view.window().is_none() {
        return Err("Drag cancelled.".into());
    }
    let image = drag_image(preview)
        .or_else(|| drag_image(FALLBACK_DRAG_ICON_PNG.to_vec()))
        .ok_or("Cannot load the drag icon.")?;
    let source = FileDragSource::alloc(mtm).set_ivars(Box::new(finished));
    let source: Retained<FileDragSource> = unsafe { msg_send![super(source), init] };
    let number = window.windowNumber();
    begin_session(
        press,
        number,
        || primary_pressed(NSEvent::pressedMouseButtons()),
        |event| {
            let fallback;
            let event = if let Some(event) = event {
                event
            } else {
                fallback = NSEvent::mouseEventWithType_location_modifierFlags_timestamp_windowNumber_context_eventNumber_clickCount_pressure(
                    NSEventType::LeftMouseDragged, window.mouseLocationOutsideOfEventStream(),
                    NSEvent::modifierFlags_class(), NSProcessInfo::processInfo().systemUptime(),
                    number, None, 0, 1, 1.0,
                ).ok_or("Cannot create a drag event.")?;
                &fallback
            };
            begin(&view, event, &source, paths, &image)
        },
    )
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn drag_operation_none_is_treated_as_cancelled() {
        assert!(!drag_operation_accepted(NSDragOperation::None));
        assert!(drag_operation_accepted(NSDragOperation::Copy));
        assert!(drag_operation_accepted(NSDragOperation::Generic));
        assert!(drag_operation_accepted(NSDragOperation::Move));
    }
}
