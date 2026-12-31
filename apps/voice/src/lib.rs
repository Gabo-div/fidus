//! Turns one voice note into text with tinyasr. Audio comes from strangers, so every step is memory-safe Rust.

use std::io::Cursor;

use symphonia::core::codecs::audio::AudioDecoderOptions;
use symphonia::core::codecs::registry::CodecRegistry;
use symphonia::core::errors::Error;
use symphonia::core::formats::probe::Hint;
use symphonia::core::formats::{FormatOptions, TrackType};
use symphonia::core::io::MediaSourceStream;
use symphonia::core::meta::MetadataOptions;
use tinyasr::lid::{self, Mode};
use tinyasr::{DEFAULT_BEAM, Files, Models, SAMPLE_RATE, Transcription};

pub const MAX_SECONDS: usize = 600;

/// Speech without a pause is still judged in pieces of this length.
const LONGEST: usize = 20 * SAMPLE_RATE as usize;

/// A language the model does not know is taken as heard from this probability on.
const SURE: f32 = 0.5;

/// How many times likelier than the language before it a new one must be.
const CLEARLY: f32 = 3.0;

/// How far past the end of one language the next one starts, at most.
const TAIL: usize = SAMPLE_RATE as usize * 3 / 10;

const OTHER_LANGUAGE: &str = "[speech in another language]";

/// The first `MAX_SECONDS` of the audio, as 16 kHz mono.
pub fn decode(audio: Vec<u8>) -> Result<Vec<f32>, String> {
    let mut codecs = CodecRegistry::new();
    symphonia::default::register_enabled_codecs(&mut codecs);
    codecs.register_audio_decoder::<symphonia_opus::OpusDecoder>();

    let source = MediaSourceStream::new(Box::new(Cursor::new(audio)), Default::default());
    let mut format = symphonia::default::get_probe()
        .probe(
            &Hint::new(),
            source,
            FormatOptions::default(),
            MetadataOptions::default(),
        )
        .map_err(|e| e.to_string())?;
    let track = format
        .default_track(TrackType::Audio)
        .ok_or("no audio track")?;
    let id = track.id;
    let params = track
        .codec_params
        .as_ref()
        .and_then(|p| p.audio())
        .ok_or("no audio codec")?;
    let mut decoder = codecs
        .make_audio_decoder(params, &AudioDecoderOptions::default())
        .map_err(|e| e.to_string())?;

    let (mut mono, mut rate, mut buf) = (Vec::new(), 0, Vec::new());
    loop {
        let packet = match format.next_packet() {
            Ok(Some(packet)) => packet,
            // A note cut short in transit still has the words before the cut.
            Ok(None) | Err(_) => break,
        };
        if packet.track_id != id {
            continue;
        }
        let decoded = match decoder.decode(&packet) {
            Ok(decoded) => decoded,
            Err(Error::DecodeError(_) | Error::IoError(_)) => continue,
            Err(e) => return Err(e.to_string()),
        };
        let (spec, channels) = (decoded.spec().rate(), decoded.spec().channels().count());
        if channels == 0 || (rate != 0 && spec != rate) {
            return Err("the audio changes format".into());
        }
        rate = spec;
        buf.clear();
        decoded.copy_to_vec_interleaved::<f32>(&mut buf);
        mono.extend(
            buf.chunks_exact(channels)
                .map(|frame| frame.iter().sum::<f32>() / channels as f32),
        );
        if mono.len() >= MAX_SECONDS * rate as usize {
            mono.truncate(MAX_SECONDS * rate as usize);
            break;
        }
    }
    if mono.is_empty() || !lid::RATES.contains(&rate) {
        return Err("no audio".into());
    }
    Ok(lid::resample(&mono, rate, SAMPLE_RATE))
}

/// The language of one stretch of speech among the ones the model knows, or none when it is clearly another.
pub fn language<'a>(
    heard: &[(&'a str, f32)],
    known: &[&str],
    before: Option<&str>,
) -> Option<&'a str> {
    if heard
        .iter()
        .any(|(code, p)| *p >= SURE && *code != "other" && !known.contains(code))
    {
        return None;
    }
    let (best, p) = heard
        .iter()
        .copied()
        .filter(|(code, _)| known.contains(code))
        .max_by(|a, b| a.1.total_cmp(&b.1))?;
    match heard.iter().find(|(code, _)| Some(*code) == before) {
        Some((code, q)) if p < q * CLEARLY => Some(code),
        _ => Some(best),
    }
}

/// Audio recognized in one language.
#[derive(Debug, PartialEq)]
pub struct Stretch<'a> {
    pub from: usize,
    pub to: usize,
    pub lang: Option<&'a str>,
}

/// Joins neighbouring ranges of speech in one language and leaves no audio out. A pause goes to the language after it:
/// a quiet first word can go unnoticed as speech.
pub fn runs<'a>(
    ranges: &[(usize, usize)],
    langs: &[Option<&'a str>],
    end: usize,
) -> Vec<Stretch<'a>> {
    let mut out: Vec<Stretch> = vec![];
    for (i, (&(start, _), &lang)) in ranges.iter().zip(langs).enumerate() {
        match out.last_mut() {
            Some(last) if last.lang == lang => {}
            last => {
                let from = if i == 0 {
                    0
                } else {
                    ranges[i - 1].1 + ((start - ranges[i - 1].1) / 2).min(TAIL)
                };
                if let Some(last) = last {
                    last.to = from;
                }
                out.push(Stretch {
                    from,
                    to: end,
                    lang,
                });
            }
        }
    }
    out
}

pub struct ModelFiles {
    pub asr: Vec<u8>,
    pub vad: Vec<u8>,
    pub lid: Vec<u8>,
}

/// The words of a recording; empty when nobody speaks.
pub fn transcribe(files: &ModelFiles, pcm: &[f32], threads: usize) -> Result<String, String> {
    let mut lid = lid::Model::from_bytes(&files.lid)?;
    lid.set_vad(&files.vad)?;
    lid.set_threads(threads);
    let ranges: Vec<_> = lid
        .speech_ranges(pcm)
        .unwrap_or_default()
        .into_iter()
        .flat_map(|(from, to)| {
            (from..to)
                .step_by(LONGEST)
                .map(move |at| (at, to.min(at + LONGEST)))
        })
        .collect();
    if ranges.is_empty() {
        return Ok(String::new());
    }

    let mut models = Models::load(Files {
        asr: &files.asr,
        vad: &files.vad,
    })?;
    models.set_threads(threads);
    let known = models.langs();
    let mut langs: Vec<Option<&str>> = vec![];
    let mut before = None;
    for &(from, to) in &ranges {
        let probs = lid.predict_parallel(&pcm[from..to], Mode::Fast);
        let lang = language(&lid.top(&probs, probs.len()), &known, before);
        before = lang.or(before);
        langs.push(lang);
    }
    if before.is_none() {
        return Err("the speech is in a language the model does not know".into());
    }

    let mut text = String::new();
    let mut add = |word: &str, join: bool| {
        if !text.is_empty() && !join {
            text.push(' ');
        }
        text.push_str(word);
    };
    for run in runs(&ranges, &langs, pcm.len()) {
        match run.lang {
            Some(lang) => {
                let hear = |beam| {
                    Transcription::new(&models, &pcm[run.from..run.to], &[lang], beam)
                        .flatten()
                        .collect::<Vec<_>>()
                };
                let mut words = hear(DEFAULT_BEAM);
                // The wide beam now and then settles on silence where the greedy one hears the sentence.
                if words.is_empty() {
                    words = hear(1);
                }
                words.iter().for_each(|w| add(&w.text, w.join));
            }
            None => add(OTHER_LANGUAGE, false),
        }
    }
    Ok(text)
}
