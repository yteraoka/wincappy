package main

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/yteraoka/wincappy/internal/capture"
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
	appOf := func(pid int32) string { return capture.AppOf(procs, pid) }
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
