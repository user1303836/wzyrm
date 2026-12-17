use std::os::fd::{AsRawFd, FromRawFd, OwnedFd};
use std::path::PathBuf;

// A pidfd still refers to the original listener if its numeric PID is reused.
pub(super) struct Process {
    pid: i32,
    fd: OwnedFd,
}

impl Process {
    pub(super) fn open(pid: i32) -> Option<Self> {
        let fd = unsafe { libc::syscall(libc::SYS_pidfd_open, pid, 0) };
        (fd >= 0).then(|| Self {
            pid,
            fd: unsafe { OwnedFd::from_raw_fd(fd as i32) },
        })
    }

    pub(super) fn path(&mut self) -> Option<PathBuf> {
        std::fs::read_link(format!("/proc/{}/exe", self.pid)).ok()
    }

    pub(super) fn terminate(&mut self) -> bool {
        unsafe {
            libc::syscall(
                libc::SYS_pidfd_send_signal,
                self.fd.as_raw_fd(),
                libc::SIGTERM,
                std::ptr::null::<libc::siginfo_t>(),
                0,
            ) == 0
        }
    }

    pub(super) fn exited(&mut self) -> bool {
        let mut pfd = libc::pollfd {
            fd: self.fd.as_raw_fd(),
            events: libc::POLLIN,
            revents: 0,
        };
        unsafe { libc::poll(&mut pfd, 1, 0) == 1 && pfd.revents & libc::POLLIN != 0 }
    }
}
