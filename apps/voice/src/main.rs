use std::io::{Read, Write};
use std::path::Path;
use std::process::ExitCode;
use std::thread::available_parallelism;

use fidus_voice::{ModelFiles, decode, transcribe};

fn run() -> Result<(), String> {
    let dir = std::env::args()
        .nth(1)
        .ok_or("usage: fidus-voice MODELS_DIR < audio")?;
    let read =
        |name: &str| std::fs::read(Path::new(&dir).join(name)).map_err(|e| format!("{name}: {e}"));
    let files = ModelFiles {
        asr: read("en-es-it-pt.tzf")?,
        vad: read("silero_vad.onnx")?,
        lid: read("tinylid.bin")?,
    };
    let mut audio = vec![];
    std::io::stdin()
        .lock()
        .read_to_end(&mut audio)
        .map_err(|e| e.to_string())?;
    // Half the logical CPUs: a second thread on the same core only adds work.
    let threads = (available_parallelism().map_or(1, |n| n.get()) / 2).clamp(1, 4);
    let text = transcribe(&files, &decode(audio)?, threads)?;
    std::io::stdout()
        .write_all(text.as_bytes())
        .map_err(|e| e.to_string())
}

fn main() -> ExitCode {
    match run() {
        Ok(()) => ExitCode::SUCCESS,
        Err(e) => {
            eprintln!("{e}");
            ExitCode::FAILURE
        }
    }
}
