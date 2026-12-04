# Output

English | [日本語](./output.ja.md)

```text
%USERPROFILE%\Recordings\wincappy\2026-11-11T1000_weekly-sync\
├── session.json       # metadata and processing state (tracks, gaps, markers, mic_mutes, screenshots, transcription, summary, speakers ...)
├── remote.wav         # remote side (the app's audio), original recording: 48 kHz stereo 16-bit PCM
├── mic.wav            # you (microphone), original recording
├── remote-16k.wav     # file to send (16 kHz, mono, 16 bit)
├── mic-16k.wav
├── mix-16k.wav        # only with --mix
├── transcript.json    # normalized transcription (segments: track, speaker, start_ms, end_ms, text, confidence; speaker_names)
├── transcript.md      # for reading (mic = "Me", remote = "Remote" / "Remote 1", "Remote 2"; "Tanaka (Remote 1)" when the name is known; 自分 / 相手 for Japanese meetings)
├── transcript.srt     # for captions and video editing
├── summary.md         # meeting summary
├── screenshots\       # screenshots taken while recording (001_00-12-34.png ...)
└── wincappy.log       # events, times and errors only (no meeting content)
```

`session.json`, `transcript.json` and `summary.md` have the same format as cappy's. Both tracks start at the same instant and have the same length, so `start_ms` in the transcript is the time from the start of the recording for both.
