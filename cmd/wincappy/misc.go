package main

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/yteraoka/wincappy/internal/capture"
	"github.com/yteraoka/wincappy/internal/config"
	"github.com/yteraoka/wincappy/internal/control"
	"github.com/yteraoka/wincappy/internal/core"
	"github.com/yteraoka/wincappy/internal/l10n"
)

func runApps(_ context.Context, args []string) error {
	fs := newFlags("apps", "")
	all := fs.Bool("all", false, l10n.T("Also list processes without an audio session", "音声を扱っていないプロセスも表示する"))
	if _, err := parse(fs, args); err != nil {
		return err
	}
	sessions, err := capture.Sessions()
	if err != nil {
		return core.Service(l10n.T("Cannot list the audio sessions: "+err.Error(), "オーディオセッションを一覧できません: "+err.Error()))
	}
	procs, _ := capture.Processes()
	parent := map[int32]int32{}
	exe := map[int32]string{}
	for _, p := range procs {
		parent[p.PID], exe[p.PID] = p.Parent, p.Exe
	}
	// the app to give --app: the top-most ancestor with the same executable name, or the session's own
	appOf := func(pid int32) string {
		name := exe[pid]
		for cur, n := pid, 0; n < 64; n++ {
			pp, ok := parent[cur]
			if !ok || pp == cur || exe[pp] == "" {
				break
			}
			if strings.EqualFold(exe[pp], "explorer.exe") || strings.EqualFold(exe[pp], "svchost.exe") || strings.EqualFold(exe[pp], "services.exe") {
				break
			}
			cur = pp
			name = exe[cur]
		}
		return name
	}
	sort.Slice(sessions, func(i, j int) bool { return sessions[i].PID < sessions[j].PID })
	fmt.Printf("%-8s %-28s %-10s %s\n", "PID", l10n.T("PROCESS", "プロセス"), l10n.T("STATE", "状態"), l10n.T("RECORD WITH", "録音するには"))
	for _, s := range sessions {
		state := l10n.T("idle", "停止中")
		if s.Playing {
			state = l10n.T("playing", "再生中")
		}
		app := appOf(s.PID)
		fmt.Printf("%-8d %-28s %-10s --app %s\n", s.PID, s.Exe, state, app)
	}
	if len(sessions) == 0 {
		fmt.Println(l10n.T("No process has an audio session. Start the meeting app (and join a meeting) first.", "音声を扱っているプロセスがありません。先に会議アプリを起動して（会議に参加して）ください。"))
	}
	if *all {
		fmt.Println()
		sort.Slice(procs, func(i, j int) bool { return strings.ToLower(procs[i].Exe) < strings.ToLower(procs[j].Exe) })
		for _, p := range procs {
			fmt.Printf("%-8d %-28s parent %d\n", p.PID, p.Exe, p.Parent)
		}
	}
	fmt.Println()
	fmt.Println(l10n.T("Recording an app includes its child processes (e.g. the WebView2 processes of Teams). Browsers play every tab's audio, so --app chrome records them all.",
		"アプリを録音すると子プロセスも含まれます（Teams の WebView2 など）。ブラウザはすべてのタブの音声を出すため、--app chrome ではすべてのタブの音声が入ります。"))
	return nil
}

func runDevices(_ context.Context, args []string) error {
	fs := newFlags("devices", "")
	outputs := fs.Bool("outputs", false, l10n.T("Also list output devices", "出力デバイスも表示する"))
	if _, err := parse(fs, args); err != nil {
		return err
	}
	show := func(title string, capture bool, list func(bool) ([]capture.Device, error)) error {
		devs, err := list(capture)
		if err != nil {
			return core.Service(l10n.T("Cannot list the devices: "+err.Error(), "デバイスを一覧できません: "+err.Error()))
		}
		fmt.Println(title)
		for _, d := range devs {
			mark := "  "
			if d.Default {
				mark = "* "
			}
			fmt.Printf("%s%s\n    %s\n", mark, d.Name, d.ID)
		}
		if len(devs) == 0 {
			fmt.Println(l10n.T("  (none)", "  （なし）"))
		}
		return nil
	}
	if err := show(l10n.T("Input devices (* = default; use the name or the ID with record --mic):", "入力デバイス（* が既定。record --mic には名前か ID を指定）:"), true, capture.Devices); err != nil {
		return err
	}
	if *outputs {
		fmt.Println()
		return show(l10n.T("Output devices:", "出力デバイス:"), false, capture.Devices)
	}
	return nil
}

func runMic(_ context.Context, args []string) error {
	fs := newFlags("mic", "[on|off|toggle] [--pid <pid>]")
	pid := fs.Int("pid", 0, l10n.T("PID of the recording (when several are running)", "録音の PID（複数動いているとき）"))
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	info, err := control.Find(*pid)
	if err != nil {
		return err
	}
	if !info.Mic {
		return core.Usage(l10n.T("This recording has no microphone (--no-mic)", "この録音はマイクを録音していません（--no-mic）"))
	}
	if len(pos) == 0 {
		printMute(info.Muted)
		return nil
	}
	arg := pos[0]
	if arg != "on" && arg != "off" && arg != "toggle" {
		return core.Usage(l10n.T("Give on, off or toggle", "on・off・toggle のいずれかを指定してください"))
	}
	r, err := control.Send(info, control.Command{Cmd: "mic", Arg: arg}, 5*time.Second)
	if err != nil {
		return err
	}
	if !r.OK {
		return core.Usage(r.Message)
	}
	printMute(r.Muted)
	return nil
}

func printMute(m bool) {
	if m {
		fmt.Println(l10n.T("🔇 mic muted", "🔇 マイクはミュート中です"))
	} else {
		fmt.Println(l10n.T("🎙  mic on", "🎙  マイクはオンです"))
	}
}

func runShot(_ context.Context, args []string) error {
	fs := newFlags("shot", "[--pid <pid>]")
	pid := fs.Int("pid", 0, l10n.T("PID of the recording (when several are running)", "録音の PID（複数動いているとき）"))
	if _, err := parse(fs, args); err != nil {
		return err
	}
	info, err := control.Find(*pid)
	if err != nil {
		return err
	}
	r, err := control.Send(info, control.Command{Cmd: "shot"}, 15*time.Second)
	if err != nil {
		return err
	}
	if !r.OK {
		return core.Service(l10n.T("Screenshot failed: "+r.Message, "スクリーンショットを撮れませんでした: "+r.Message))
	}
	fmt.Println(r.Message)
	return nil
}

// --- init ---

func ask(in *bufio.Reader, label, def string) string {
	if def != "" {
		fmt.Printf("%s [%s]: ", label, def)
	} else {
		fmt.Printf("%s: ", label)
	}
	line, _ := in.ReadString('\n')
	line = strings.TrimSpace(line)
	if line == "" {
		return def
	}
	return line
}

func choose(in *bufio.Reader, label string, options []string, def string) string {
	for {
		v := ask(in, label+" ("+strings.Join(options, " / ")+")", def)
		for _, o := range options {
			if strings.EqualFold(o, v) {
				return o
			}
		}
		fmt.Println(l10n.T("Choose one of: ", "次から選んでください: ") + strings.Join(options, ", "))
	}
}

func runInit(_ context.Context, args []string) error {
	fs := newFlags("init", "[--force]")
	force := fs.Bool("force", false, l10n.T("Overwrite an existing config file", "既存の設定ファイルを上書きする"))
	cfgPath := fs.String("config", "", l10n.T("Config file to create", "作成する設定ファイル"))
	if _, err := parse(fs, args); err != nil {
		return err
	}
	path := *cfgPath
	if path == "" {
		path = config.DefaultPath()
	}
	path = core.ExpandHome(path)
	if core.Exists(path) && !*force {
		return core.Usage(l10n.T("The config file already exists: "+path, "設定ファイルはすでにあります: "+path),
			l10n.T("Edit it, or run `wincappy init --force` to create it again", "編集するか、`wincappy init --force` で作り直してください"))
	}
	in := bufio.NewReader(os.Stdin)
	fmt.Println(l10n.T("Creating "+path+" (press Enter to accept the value in brackets)", path+" を作成します（[] の値でよければ Enter）"))
	def := map[string]any{}
	def["language"] = ask(in, l10n.T("Meeting language", "会議の言語"), config.DefaultLanguage)
	def["output_dir"] = ask(in, l10n.T("Where to save recordings", "録音の保存先"), config.DefaultOutputDir)
	provider := choose(in, l10n.T("Transcription provider", "文字起こしのプロバイダ"), []string{"google", "aws", "azure", "none"}, "google")
	def["transcribe"] = map[string]any{"provider": provider}
	summaryProvider := ""
	switch provider {
	case "google":
		def["google"] = map[string]any{
			"project_id": ask(in, l10n.T("Google Cloud project ID", "Google Cloud のプロジェクト ID"), ""),
			"bucket":     ask(in, l10n.T("Cloud Storage bucket for the audio to send", "送信する音声を一時的に置く Cloud Storage バケット"), ""),
		}
	case "aws":
		aws := map[string]any{
			"region": ask(in, l10n.T("AWS region", "AWS のリージョン"), "ap-northeast-1"),
			"bucket": ask(in, l10n.T("S3 bucket for the audio to send", "送信する音声を一時的に置く S3 バケット"), ""),
		}
		if pr := ask(in, l10n.T("AWS profile (empty = default credentials)", "AWS のプロファイル（空なら既定の認証情報）"), ""); pr != "" {
			aws["profile"] = pr
		}
		def["aws"] = aws
	case "azure":
		def["azure"] = map[string]any{"endpoint": ask(in, l10n.T("Azure Speech endpoint (https://<resource>.cognitiveservices.azure.com)", "Azure Speech のエンドポイント（https://<リソース名>.cognitiveservices.azure.com）"), "")}
		summaryProvider = choose(in, l10n.T("Summary provider (azure cannot summarize)", "要約のプロバイダ（azure では要約できません）"), []string{"google", "aws", "local", "none"}, "none")
		switch summaryProvider {
		case "google":
			def["google"] = map[string]any{"project_id": ask(in, l10n.T("Google Cloud project ID", "Google Cloud のプロジェクト ID"), "")}
		case "aws":
			def["aws"] = map[string]any{"region": ask(in, l10n.T("AWS region", "AWS のリージョン"), "ap-northeast-1")}
		}
	}
	if provider != "none" {
		sum := map[string]any{}
		if summaryProvider != "" {
			sum["provider"] = summaryProvider
		}
		auto := choose(in, l10n.T("Summarize automatically after transcribing?", "文字起こしの後に自動で要約しますか？"), []string{"yes", "no"}, "no")
		sum["auto"] = auto == "yes"
		if summaryProvider == "aws" || provider == "aws" && summaryProvider == "" {
			sum["region"] = ask(in, l10n.T("Bedrock inference profile scope (global / jp / us / eu / apac)", "Bedrock の推論プロファイルの範囲（global / jp / us / eu / apac）"), "jp")
		}
		def["summary"] = sum
	}
	var b bytes.Buffer
	b.WriteString(l10n.T("# wincappy config. See config.example.toml for every setting.\n", "# wincappy の設定。すべての項目は config.example.toml を参照してください。\n"))
	if err := toml.NewEncoder(&b).Encode(map[string]any{"profiles": map[string]any{"default": def}}); err != nil {
		return err
	}
	if _, err := config.Parse(b.String(), path); err != nil {
		return err
	}
	if err := core.CreatePrivateDir(filepath.Dir(path)); err != nil {
		return core.IO(err.Error())
	}
	if err := core.WriteFileAtomic(path, b.Bytes()); err != nil {
		return core.IO(err.Error())
	}
	fmt.Println(l10n.T("Created: ", "作成しました: ") + path)
	fmt.Println(l10n.T("Next: run `wincappy doctor` to check the settings and authentication.", "次に `wincappy doctor` で設定と認証を確認してください。"))
	return nil
}
