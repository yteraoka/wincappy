// Command wincappy records the audio of a meeting app and the microphone on Windows as separate
// tracks, transcribes them in the cloud and summarizes the meeting.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"

	"github.com/yteraoka/wincappy/internal/config"
	"github.com/yteraoka/wincappy/internal/core"
	"github.com/yteraoka/wincappy/internal/l10n"
)

type command struct {
	name    string
	summary func() string
	run     func(ctx context.Context, args []string) error
}

func commands() []command {
	return []command{
		{"init", func() string {
			return l10n.T("Create the config file interactively", "設定ファイルを対話式で作成する")
		}, runInit},
		{"doctor", func() string {
			return l10n.T("Check Windows, devices, authentication, settings and buckets", "Windows・デバイス・認証・設定・バケットを確認する")
		}, runDoctor},
		{"apps", func() string {
			return l10n.T("List the processes that have audio sessions", "音声を扱っているプロセスを一覧する")
		}, runApps},
		{"devices", func() string {
			return l10n.T("List the input (and output) devices", "入力（と出力）デバイスを一覧する")
		}, runDevices},
		{"record", func() string {
			return l10n.T("Record the target app's audio (remote) and the microphone (you) as separate tracks", "対象アプリの音声（相手）とマイク（自分）を別トラックで録音する")
		}, runRecord},
		{"transcribe", func() string {
			return l10n.T("Transcribe a recorded session", "録音したセッションを文字起こしする")
		}, runTranscribe},
		{"summarize", func() string {
			return l10n.T("Summarize a transcribed session", "文字起こししたセッションを要約する")
		}, runSummarize},
		{"speakers", func() string {
			return l10n.T("Work out or set the speakers' names in the transcript", "文字起こしの話者の名前を推定・指定する")
		}, runSpeakers},
		{"mic", func() string {
			return l10n.T("Mute / unmute the mic of a running recording", "録音中のマイクをミュート / 解除する")
		}, runMic},
		{"shot", func() string {
			return l10n.T("Take a screenshot of the recording target's window", "録音対象のウインドウのスクリーンショットを撮る")
		}, runShot},
		{"recover", func() string {
			return l10n.T("Repair a session that ended abnormally", "異常終了したセッションを修復する")
		}, runRecover},
		{"version", func() string { return l10n.T("Show the version", "バージョンを表示する") }, runVersion},
	}
}

func usage(w io.Writer) {
	fmt.Fprintln(w, l10n.T("Usage: wincappy <command> [options]", "使い方: wincappy <コマンド> [オプション]"))
	fmt.Fprintln(w)
	for _, c := range commands() {
		fmt.Fprintf(w, "  %-11s %s\n", c.name, c.summary())
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, l10n.T("Run `wincappy <command> -h` for the options of a command.", "各コマンドのオプションは `wincappy <コマンド> -h` で確認できます。"))
}

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) == 0 {
		usage(os.Stdout)
		if !core.Exists(config.DefaultPath()) {
			fmt.Println()
			fmt.Println(l10n.T("There is no config file yet. Create one with `wincappy init`.", "設定ファイルがまだありません。`wincappy init` で作成してください。"))
		}
		return 0
	}
	name := args[0]
	if name == "-h" || name == "--help" || name == "help" {
		usage(os.Stdout)
		return 0
	}
	if name == "--version" {
		name = "version"
	}
	for _, c := range commands() {
		if c.name != name {
			continue
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		err := c.run(ctx, args[1:])
		core.Console.ClearStatus()
		core.Log.Close()
		return report(err)
	}
	fmt.Fprintln(os.Stderr, l10n.T("Unknown command: ", "不明なコマンドです: ")+name)
	usage(os.Stderr)
	return 1
}

func report(err error) int {
	if err == nil {
		return 0
	}
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	if errors.Is(err, context.Canceled) {
		fmt.Fprintln(os.Stderr, l10n.T("Interrupted", "中断しました"))
		return 130
	}
	var ce *core.Error
	if errors.As(err, &ce) {
		fmt.Fprintln(os.Stderr, l10n.T("Error: ", "エラー: ")+ce.Message)
		if ce.Hint != "" {
			fmt.Fprintln(os.Stderr, l10n.T("Hint: ", "ヒント: ")+ce.Hint)
		}
	} else {
		fmt.Fprintln(os.Stderr, l10n.T("Error: ", "エラー: ")+err.Error())
	}
	return core.ExitCode(err)
}

// --- flags ---

// multi is a repeatable string flag.
type multi []string

func (m *multi) String() string     { return strings.Join(*m, ",") }
func (m *multi) Set(v string) error { *m = append(*m, v); return nil }

// optBool is a bool flag that remembers whether it was given.
type optBool struct {
	set, val bool
}

func (o *optBool) String() string     { return fmt.Sprint(o.val) }
func (o *optBool) IsBoolFlag() bool   { return true }
func (o *optBool) Set(v string) error { o.set = true; o.val = v == "true" || v == "1"; return nil }

// optString is a string flag that remembers whether it was given.
type optString struct {
	set bool
	val string
}

func (o *optString) String() string     { return o.val }
func (o *optString) Set(v string) error { o.set = true; o.val = v; return nil }

func (o *optString) ptr() *string {
	if !o.set {
		return nil
	}
	return &o.val
}

// newFlags creates a flag set with the usage of a command.
func newFlags(name, synopsis string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(os.Stdout)
	fs.Usage = func() {
		fmt.Println(l10n.T("Usage: ", "使い方: ") + "wincappy " + name + " " + synopsis)
		fmt.Println()
		fs.PrintDefaults()
	}
	return fs
}

// parse parses flags anywhere among the arguments and returns the positional arguments.
func parse(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil, err
			}
			return nil, core.Usage(err.Error(), l10n.T("See `wincappy "+fs.Name()+" -h`", "`wincappy "+fs.Name()+" -h` を参照してください"))
		}
		rest := fs.Args()
		if len(rest) == 0 {
			return pos, nil
		}
		if rest[0] == "--" {
			return append(pos, rest[1:]...), nil
		}
		pos = append(pos, rest[0])
		args = rest[1:]
	}
}

// common options: --profile, -v
type common struct {
	profile string
	verbose bool
	config  string
}

func (c *common) register(fs *flag.FlagSet) {
	fs.StringVar(&c.profile, "profile", "", l10n.T("Config profile (default: default)", "設定のプロファイル（既定: default）"))
	fs.BoolVar(&c.verbose, "v", false, l10n.T("Verbose log", "詳細なログを出す"))
	fs.BoolVar(&c.verbose, "verbose", false, l10n.T("Verbose log", "詳細なログを出す"))
	fs.StringVar(&c.config, "config", "", l10n.T("Config file (default: WINCAPPY_CONFIG or %APPDATA%\\wincappy\\config.toml)", "設定ファイル（既定: WINCAPPY_CONFIG か %APPDATA%\\wincappy\\config.toml）"))
}

func (c *common) load() (config.Profile, error) {
	core.Log.Verbose = c.verbose
	cfg, err := config.Load(c.config)
	if err != nil {
		return config.Profile{}, err
	}
	return cfg.Profile(c.profile)
}

// sessionDir takes the one session directory argument.
func sessionDir(pos []string, cmd string) (string, error) {
	if len(pos) != 1 {
		return "", core.Usage(l10n.T("Give one session directory", "セッションディレクトリを 1 つ指定してください"),
			l10n.T("e.g. wincappy "+cmd+" %USERPROFILE%\\Recordings\\wincappy\\2026-11-11T1000_weekly-sync", "例: wincappy "+cmd+" %USERPROFILE%\\Recordings\\wincappy\\2026-11-11T1000_weekly-sync"))
	}
	dir := core.ExpandHome(pos[0])
	if !core.Exists(dir) {
		return "", core.TargetMissing(l10n.T("No such directory: "+dir, "ディレクトリがありません: "+dir))
	}
	return dir, nil
}

func runVersion(context.Context, []string) error {
	fmt.Println("wincappy " + core.Version)
	return nil
}
