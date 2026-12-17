package sift

import "testing"

func TestAlternateAudioTracks(t *testing.T) {
	info := &ytdlpInfo{Formats: []ytdlpFormat{
		{FormatID: "v", VCodec: "avc1", ACodec: "none", Width: 1280, Height: 720},
		{FormatID: "low", ACodec: "mp4a.40.2", ABR: 64, AudioChannels: 2, Language: "zh-Hans"},
		{FormatID: "en", ACodec: "opus", ABR: 128, AudioChannels: 2, Language: "en"},
		{FormatID: "zh", ACodec: "mp4a.40.2", ABR: 192, AudioChannels: 2, Language: "zh-Hans", Filesize: 1250000},
		{FormatID: "surround", ACodec: "mp4a.40.2", ABR: 160, AudioChannels: 6, Language: "zh-Hans"},
		{FormatID: "alternative", ACodec: "opus", ABR: 128, AudioChannels: 2, Language: "zh-Hans"},
		{FormatID: "mixed", VCodec: "avc1", ACodec: "opus", ABR: 300, Width: 640, Height: 360},
	}}
	opts := buildQualityOptions(info, "", true)
	want := []string{"v+zh", "mixed", "zh", "zh", "surround", "en", "alternative"}
	if len(opts) != len(want) {
		t.Fatalf("unexpected options: %+v", opts)
	}
	for i, format := range want {
		if opts[i].Index != i || opts[i].Format != format {
			t.Fatalf("wrong option at %d: %+v", i, opts[i])
		}
	}
	if opts[2].AudioCodec != "AAC" || opts[2].Size != 1250000 || opts[3].Convert != "mp3" || opts[5].AudioLanguage != "en" || opts[6].AudioCodec != "Opus" {
		t.Fatalf("bad audio metadata: %+v", opts)
	}
	if opts := buildQualityOptions(&ytdlpInfo{Formats: info.Formats[:1]}, "", true); len(opts) != 1 || opts[0].Format != "v" {
		t.Fatalf("unexpected audio: %+v", opts)
	}
}
