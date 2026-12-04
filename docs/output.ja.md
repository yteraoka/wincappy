# 出力

[English](./output.md) | 日本語

```text
%USERPROFILE%\Recordings\wincappy\2026-11-11T1000_weekly-sync\
├── session.json       # メタデータと処理の状態（tracks、gaps、markers、mic_mutes、screenshots、transcription、summary、speakers など）
├── remote.wav         # 相手（アプリの音声）の元の録音: 48 kHz・ステレオ・16 ビット PCM
├── mic.wav            # 自分（マイク）の元の録音
├── remote-16k.wav     # 送信用ファイル（16 kHz・モノラル・16 ビット）
├── mic-16k.wav
├── mix-16k.wav        # --mix のときだけ
├── transcript.json    # 正規化した文字起こし（segments: track、speaker、start_ms、end_ms、text、confidence。speaker_names）
├── transcript.md      # 読む用（mic は「自分」、remote は「相手」/「相手 1」「相手 2」。名前が分かれば「田中（相手 1）」。英語の会議では Me / Remote）
├── transcript.srt     # 字幕・動画編集用
├── summary.md         # 会議の要約
├── screenshots\       # 録音中のスクリーンショット（001_00-12-34.png など）
└── wincappy.log       # イベント・時刻・エラーのみ（会議の内容は含みません）
```

`session.json`、`transcript.json`、`summary.md` は cappy と同じ形式です。2 つのトラックは同じ時刻に始まり同じ長さなので、文字起こしの `start_ms` はどちらのトラックでも録音開始からの時刻です。
