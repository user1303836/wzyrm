use std::ffi::OsStr;
use std::os::unix::ffi::OsStrExt;
use std::path::PathBuf;

use mach2::mach_port::mach_port_deallocate;
use mach2::message::audit_token_t as AuditToken;
use mach2::task::task_info;
use mach2::task_info::{TASK_AUDIT_TOKEN, TASK_AUDIT_TOKEN_COUNT};
use mach2::traps::mach_task_self;

extern "C" {
    fn task_name_for_pid(task: u32, pid: i32, port: *mut u32) -> i32;
    fn proc_pidpath_audittoken(token: *mut AuditToken, buffer: *mut libc::c_void, len: u32) -> i32;
    fn proc_signal_with_audittoken(token: *mut AuditToken, sig: i32) -> i32;
}

// The kernel checks the PID generation in the audit token, including at signal time.
pub(super) struct Process(AuditToken);

impl Process {
    pub(super) fn open(pid: i32) -> Option<Self> {
        let mut port = 0;
        let mut token = AuditToken::default();
        let mut count = TASK_AUDIT_TOKEN_COUNT;
        unsafe {
            let me = mach_task_self();
            if task_name_for_pid(me, pid, &mut port) != 0 {
                return None;
            }
            let result = task_info(
                port,
                TASK_AUDIT_TOKEN,
                token.val.as_mut_ptr().cast(),
                &mut count,
            );
            mach_port_deallocate(me, port);
            (result == 0 && count == TASK_AUDIT_TOKEN_COUNT && token.val[5] == pid as u32)
                .then_some(Self(token))
        }
    }

    pub(super) fn path(&mut self) -> Option<PathBuf> {
        let mut buf = [0u8; 4096];
        let n = unsafe {
            proc_pidpath_audittoken(&mut self.0, buf.as_mut_ptr().cast(), buf.len() as u32)
        };
        (n > 0).then(|| PathBuf::from(OsStr::from_bytes(&buf[..n as usize])))
    }

    pub(super) fn terminate(&mut self) -> bool {
        unsafe { proc_signal_with_audittoken(&mut self.0, libc::SIGTERM) == 0 }
    }

    pub(super) fn exited(&mut self) -> bool {
        self.path().is_none()
    }
}
