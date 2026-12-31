use fidus_voice::{MAX_SECONDS, Stretch, decode, language, runs};

fn wav(rate: u32, channels: u16, samples: &[i16]) -> Vec<u8> {
    let data: Vec<u8> = samples.iter().flat_map(|s| s.to_le_bytes()).collect();
    let mut out = b"RIFF".to_vec();
    out.extend((36 + data.len() as u32).to_le_bytes());
    out.extend(b"WAVEfmt ");
    out.extend(16u32.to_le_bytes());
    out.extend(1u16.to_le_bytes());
    out.extend(channels.to_le_bytes());
    out.extend(rate.to_le_bytes());
    out.extend((rate * channels as u32 * 2).to_le_bytes());
    out.extend((channels * 2).to_le_bytes());
    out.extend(16u16.to_le_bytes());
    out.extend(b"data");
    out.extend((data.len() as u32).to_le_bytes());
    out.extend(data);
    out
}

#[test]
fn audio_becomes_16_khz_mono() {
    let stereo: Vec<i16> = (0..48_000).flat_map(|_| [16_384, 0]).collect();
    let pcm = decode(wav(48_000, 2, &stereo)).unwrap();
    assert!(pcm.len().abs_diff(16_000) < 50, "{} samples", pcm.len());
    assert!(
        (pcm[8_000] - 0.25).abs() < 0.01,
        "both channels count: {}",
        pcm[8_000]
    );
}

#[test]
fn a_recording_longer_than_the_limit_is_cut() {
    let long = vec![0i16; 8_000 * (MAX_SECONDS + 5)];
    let pcm = decode(wav(8_000, 1, &long)).unwrap();
    assert!(
        pcm.len().abs_diff(16_000 * MAX_SECONDS) < 16_000,
        "{} samples",
        pcm.len()
    );
}

#[test]
fn what_is_not_audio_is_an_error() {
    assert!(decode(b"not audio".to_vec()).is_err());
    assert!(decode(vec![]).is_err());
}

const KNOWN: [&str; 4] = ["en", "es", "it", "pt"];

#[test]
fn a_stretch_is_in_the_likeliest_language_the_model_knows() {
    assert_eq!(
        language(&[("es", 0.96), ("en", 0.01)], &KNOWN, None),
        Some("es")
    );
    // Unsure, but no other language stands out.
    assert_eq!(
        language(&[("am", 0.42), ("en", 0.27), ("my", 0.12)], &KNOWN, None),
        Some("en")
    );
}

#[test]
fn a_language_the_model_does_not_know_is_not_forced_into_one_it_does() {
    assert_eq!(language(&[("fr", 0.94), ("en", 0.01)], &KNOWN, None), None);
    assert_eq!(
        language(&[("fr", 0.94), ("es", 0.02)], &KNOWN, Some("es")),
        None
    );
    // tinylid's "other" is sound it cannot place, not a language.
    assert_eq!(
        language(&[("other", 0.6), ("es", 0.2)], &KNOWN, None),
        Some("es")
    );
}

#[test]
fn the_language_changes_only_when_the_new_one_is_clearly_likelier() {
    assert_eq!(
        language(&[("en", 0.41), ("es", 0.03)], &KNOWN, Some("es")),
        Some("en")
    );
    assert_eq!(
        language(&[("pt", 0.40), ("es", 0.30)], &KNOWN, Some("es")),
        Some("es")
    );
}

#[test]
fn neighbours_in_one_language_are_heard_together_and_no_audio_is_left_out() {
    let ranges = [(100, 200), (300, 400), (600, 700), (900, 950)];
    let langs = [Some("es"), Some("es"), Some("en"), None];
    assert_eq!(
        runs(&ranges, &langs, 1000),
        [
            Stretch {
                from: 0,
                to: 500,
                lang: Some("es")
            },
            Stretch {
                from: 500,
                to: 800,
                lang: Some("en")
            },
            Stretch {
                from: 800,
                to: 1000,
                lang: None
            }
        ]
    );
    assert!(runs(&[], &[], 1000).is_empty());
}

#[test]
fn a_long_pause_goes_to_the_stretch_after_it_which_may_start_too_quietly_to_notice() {
    let second = 16_000;
    let cut = runs(
        &[(0, second), (5 * second, 6 * second)],
        &[Some("es"), Some("en")],
        7 * second,
    )[1]
    .from;
    assert!(cut > second && cut < 2 * second, "{cut}");
}
