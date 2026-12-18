use std::{
    collections::HashMap,
    ffi::{c_char, c_void},
    panic::{AssertUnwindSafe, catch_unwind},
    slice,
    sync::{Arc, Mutex, OnceLock},
    time::Duration,
};

use pi_shell::{
    Shell, ShellRunOptions, ShellRunResult,
    cancel::{AbortReason, CancelToken},
};
use tokio::runtime::Runtime;

const HEADER_LEN: usize = 20;
const NO_EXIT_CODE: i32 = i32::MIN;
const CANCELLED: u32 = 1;
const TIMED_OUT: u32 = 2;

#[repr(C)]
pub struct GrBuffer {
    ptr: *mut c_char,
    len: usize,
}

struct GrShell {
    inner: Arc<Shell>,
    cancels: Mutex<CancelRegistry>,
    output: Mutex<OutputState>,
}

#[derive(Default)]
struct OutputState {
    rx: Option<flume::Receiver<String>>,
    tx: Option<flume::Sender<String>>,
    log: String,
    done: bool,
}

#[derive(Default)]
struct CancelRegistry {
    tokens: HashMap<u64, CancelToken>,
    latest: u64,
    pending: Option<u64>,
}

fn runtime() -> Result<&'static Runtime, String> {
    static RUNTIME: OnceLock<Result<Runtime, String>> = OnceLock::new();
    RUNTIME
        .get_or_init(|| Runtime::new().map_err(|err| err.to_string()))
        .as_ref()
        .map_err(Clone::clone)
}

unsafe fn string_arg<'a>(ptr: *const c_char, len: usize) -> Result<Option<&'a str>, String> {
    if ptr.is_null() {
        return Ok(None);
    }
    // SAFETY: the Go caller keeps the byte buffer alive for this synchronous call.
    let bytes = unsafe { slice::from_raw_parts(ptr.cast::<u8>(), len) };
    std::str::from_utf8(bytes)
        .map(Some)
        .map_err(|err| err.to_string())
}

fn into_buffer(bytes: Vec<u8>) -> GrBuffer {
    let mut bytes = bytes.into_boxed_slice();
    let buffer = GrBuffer {
        ptr: bytes.as_mut_ptr().cast(),
        len: bytes.len(),
    };
    std::mem::forget(bytes);
    buffer
}

fn write_result(out: *mut GrBuffer, result: Result<GrBuffer, String>) -> i32 {
    if out.is_null() {
        return 1;
    }
    let (status, buffer) = match result {
        Ok(buffer) => (0, buffer),
        Err(message) => (1, into_buffer(message.into_bytes())),
    };
    // SAFETY: Go supplies a valid, unique output pointer for the call duration.
    unsafe { out.write(buffer) };
    status
}

fn encode_result(result: &ShellRunResult, output: String) -> Result<GrBuffer, String> {
    let cwd = result.working_dir.as_deref().unwrap_or("");
    let cwd_len = u32::try_from(cwd.len()).map_err(|_| "working directory too large".to_owned())?;
    let output_len =
        u32::try_from(output.len()).map_err(|_| "shell output exceeds 4 GiB".to_owned())?;
    let total = HEADER_LEN
        .checked_add(cwd.len())
        .and_then(|len| len.checked_add(output.len()))
        .ok_or_else(|| "shell result too large".to_owned())?;
    let mut flags = 0;
    if result.cancelled {
        flags |= CANCELLED;
    }
    if result.timed_out {
        flags |= TIMED_OUT;
    }
    let mut bytes = Vec::with_capacity(total);
    bytes.extend_from_slice(&result.exit_code.unwrap_or(NO_EXIT_CODE).to_le_bytes());
    bytes.extend_from_slice(&flags.to_le_bytes());
    bytes.extend_from_slice(&cwd_len.to_le_bytes());
    bytes.extend_from_slice(&output_len.to_le_bytes());
    bytes.extend_from_slice(&0u32.to_le_bytes());
    bytes.extend_from_slice(cwd.as_bytes());
    bytes.extend_from_slice(output.as_bytes());
    Ok(into_buffer(bytes))
}

#[unsafe(no_mangle)]
pub extern "C" fn gr_shell_new() -> *mut c_void {
    catch_unwind(AssertUnwindSafe(|| {
        Box::into_raw(Box::new(GrShell {
            inner: Arc::new(Shell::new(None)),
            cancels: Mutex::new(CancelRegistry::default()),
            output: Mutex::new(OutputState::default()),
        }))
        .cast()
    }))
    .unwrap_or(std::ptr::null_mut())
}

#[unsafe(no_mangle)]
pub unsafe extern "C" fn gr_shell_cancel(handle: *mut c_void, mut run_id: u64) -> i32 {
    catch_unwind(AssertUnwindSafe(|| {
        if handle.is_null() {
            return 1;
        }
        // SAFETY: Go prevents Close while a cancel call holds its read lock.
        let shell = unsafe { &*handle.cast::<GrShell>() };
        let mut cancels = match shell.cancels.lock() {
            Ok(cancels) => cancels,
            Err(poisoned) => poisoned.into_inner(),
        };
        if run_id == 0 {
            run_id = cancels.latest;
            if run_id == 0 {
                drop(cancels);
                return match runtime() {
                    Ok(runtime) => {
                        runtime.block_on(shell.inner.abort());
                        0
                    }
                    Err(_) => 1,
                };
            }
        }
        if cancels.latest != run_id {
            cancels.pending = Some(run_id);
            return 0;
        }
        if let Some(token) = cancels.tokens.get_mut(&run_id) {
            token.emplace_abort_token().abort(AbortReason::User);
            return 0;
        }
        1
    }))
    .unwrap_or(1)
}

#[unsafe(no_mangle)]
pub unsafe extern "C" fn gr_shell_run(
    handle: *mut c_void,
    run_id: u64,
    command: *const c_char,
    command_len: usize,
    cwd: *const c_char,
    cwd_len: usize,
    env_json: *const c_char,
    env_json_len: usize,
    timeout_ms: u64,
    out: *mut GrBuffer,
) -> i32 {
    let result = catch_unwind(AssertUnwindSafe(|| -> Result<GrBuffer, String> {
        if handle.is_null() || command.is_null() || run_id == 0 {
            return Err("nil shell, command, or run ID".into());
        }
        // SAFETY: Go guarantees a live handle and input buffers for this call.
        let shell = unsafe { &*handle.cast::<GrShell>() };
        // SAFETY: input validity is guaranteed by the Go wrapper.
        let command = unsafe { string_arg(command, command_len) }?
            .ok_or_else(|| "nil command".to_string())?
            .to_owned();
        // SAFETY: input validity is guaranteed by the Go wrapper.
        let cwd = unsafe { string_arg(cwd, cwd_len) }?
            .filter(|_| !cwd.is_null())
            .map(str::to_owned);
        // SAFETY: input validity is guaranteed by the Go wrapper.
        let env = match unsafe { string_arg(env_json, env_json_len) }? {
            Some(json) => Some(
                serde_json::from_str::<HashMap<String, String>>(json)
                    .map_err(|err| format!("invalid environment: {err}"))?,
            ),
            None => None,
        };
        let timeout = (timeout_ms > 0).then(|| Duration::from_millis(timeout_ms));
        let options = ShellRunOptions {
            command,
            cwd,
            env,
            timeout_ms: None,
            filesystem: None,
        };
        let mut token = CancelToken::with_timeout(timeout);
        token.emplace_abort_token();
        let mut cancels = shell
            .cancels
            .lock()
            .unwrap_or_else(|poisoned| poisoned.into_inner());
        if cancels.pending == Some(run_id) {
            cancels.pending = None;
            token.emplace_abort_token().abort(AbortReason::User);
        }
        cancels.latest = run_id;
        cancels.tokens.insert(run_id, token.clone());
        drop(cancels);
        let _registration = CancelRegistration { shell, run_id };
        let (tx, rx) = flume::unbounded();
        let inner = Arc::clone(&shell.inner);
        let cancel_check = token.clone();
        if cancel_check.aborted() {
            return encode_result(
                &ShellRunResult {
                    exit_code: None,
                    cancelled: true,
                    timed_out: false,
                    minimized: None,
                    working_dir: None,
                },
                String::new(),
            );
        }
        *shell
            .output
            .lock()
            .unwrap_or_else(|poisoned| poisoned.into_inner()) = OutputState {
            rx: Some(rx),
            tx: Some(tx.clone()),
            ..OutputState::default()
        };
        let mut result = runtime()?
            .block_on(inner.run(options, Some(tx.clone()), token))
            .map_err(|err| err.to_string())?;
        if cancel_check.aborted() {
            // pi-shell marks User cancellation as an ordinary interrupted exit.
            // Normalize it at the FFI boundary so every cancellation is visible.
            result.cancelled = true;
            result.exit_code = None;
            result.working_dir = None;
        }
        let output = {
            let mut state = shell
                .output
                .lock()
                .unwrap_or_else(|poisoned| poisoned.into_inner());
            state.tx.take();
            if let Some(rx) = state.rx.take() {
                for chunk in rx.drain() {
                    state.log.push_str(&chunk);
                }
            }
            state.done = true;
            std::mem::take(&mut state.log)
        };
        encode_result(&result, output)
    }))
    .unwrap_or_else(|_| Err("Rust panicked while executing shell command".into()));
    write_result(out, result)
}

#[unsafe(no_mangle)]
pub unsafe extern "C" fn gr_shell_read(handle: *mut c_void, out: *mut GrBuffer) -> i32 {
    let result = catch_unwind(AssertUnwindSafe(|| -> Result<GrBuffer, String> {
        if handle.is_null() || out.is_null() {
            return Err("nil shell or output".into());
        }
        // SAFETY: Go keeps the handle alive while Run holds its read lock.
        let shell = unsafe { &*handle.cast::<GrShell>() };
        let (rx, done) = {
            let state = shell
                .output
                .lock()
                .unwrap_or_else(|poisoned| poisoned.into_inner());
            (state.rx.clone(), state.done)
        };
        if done {
            return Ok(into_buffer(Vec::new()));
        }
        let Some(rx) = rx else {
            return Ok(into_buffer(Vec::new()));
        };
        let chunk = match rx.recv_timeout(Duration::from_millis(20)) {
            Ok(chunk) => {
                shell
                    .output
                    .lock()
                    .unwrap_or_else(|poisoned| poisoned.into_inner())
                    .log
                    .push_str(&chunk);
                chunk.into_bytes()
            }
            Err(flume::RecvTimeoutError::Timeout | flume::RecvTimeoutError::Disconnected) => {
                Vec::new()
            }
        };
        // SAFETY: Go supplies a unique output pointer for this call.
        unsafe { out.write(into_buffer(chunk)) };
        Ok(into_buffer(Vec::new()))
    }));
    match result {
        Ok(Ok(_)) => 0,
        Ok(Err(message)) => write_result(out, Err(message)),
        Err(_) => write_result(out, Err("Rust panicked while reading shell output".into())),
    }
}

struct CancelRegistration<'a> {
    shell: &'a GrShell,
    run_id: u64,
}

impl Drop for CancelRegistration<'_> {
    fn drop(&mut self) {
        let mut cancels = self
            .shell
            .cancels
            .lock()
            .unwrap_or_else(|poisoned| poisoned.into_inner());
        cancels.tokens.remove(&self.run_id);
        if cancels.latest == self.run_id {
            cancels.latest = 0;
        }
    }
}

#[unsafe(no_mangle)]
pub unsafe extern "C" fn gr_shell_free(handle: *mut c_void) {
    if !handle.is_null() {
        let _ = catch_unwind(AssertUnwindSafe(|| {
            // SAFETY: Go calls this exactly once after all methods release their locks.
            drop(unsafe { Box::from_raw(handle.cast::<GrShell>()) });
        }));
    }
}

#[unsafe(no_mangle)]
pub unsafe extern "C" fn gr_buffer_free(buffer: GrBuffer) {
    if !buffer.ptr.is_null() {
        // SAFETY: buffers originate from into_buffer and are freed exactly once.
        drop(unsafe { Box::from_raw(slice::from_raw_parts_mut(buffer.ptr, buffer.len)) });
    }
}
