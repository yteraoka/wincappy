package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/yteraoka/wincappy/internal/config"
	"github.com/yteraoka/wincappy/internal/configedit"
	"github.com/yteraoka/wincappy/internal/core"
	"github.com/yteraoka/wincappy/internal/l10n"
)

func configUsage() {
	fmt.Println(l10n.T("Usage: cappy config <show | edit> [options]", "使い方: cappy config <show | edit> [オプション]"))
	fmt.Println()
	fmt.Println("  show   " + l10n.T("Show the settings of each profile (default)", "各プロファイルの設定を表示する（既定）"))
	fmt.Println("  edit   " + l10n.T("Edit the config file on a full screen (creates it if needed)", "全画面で設定ファイルを編集する（なければ作成する）"))
	fmt.Println()
	fmt.Println(l10n.T("Config file: WINCAPPY_CONFIG, or %APPDATA%\\wincappy\\config.toml", "設定ファイル: WINCAPPY_CONFIG、なければ %APPDATA%\\wincappy\\config.toml"))
}

func runConfig(ctx context.Context, args []string) error {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		if len(args) > 0 && (args[0] == "-h" || args[0] == "--help" || args[0] == "-help") {
			configUsage()
			return nil
		}
		return runConfigShow(ctx, args)
	}
	switch args[0] {
	case "show":
		return runConfigShow(ctx, args[1:])
	case "edit":
		return runConfigEdit(ctx, args[1:])
	case "help":
		configUsage()
		return nil
	}
	return core.Usage(l10n.T("Unknown subcommand: config "+args[0], "不明なサブコマンドです: config "+args[0]),
		l10n.T("Use `cappy config show` or `cappy config edit`", "`cappy config show` か `cappy config edit` を使ってください"))
}

func configPath(flagValue string) string {
	if flagValue != "" {
		return core.ExpandHome(flagValue)
	}
	return config.DefaultPath()
}

func runConfigShow(_ context.Context, args []string) error {
	fs := newFlags("config show", "[--profile <name>] [--raw | --path]")
	fs.Usage = func() {
		fmt.Println(l10n.T("Usage: ", "使い方: ") + "cappy config show [--profile <name>] [--raw | --path]")
		fmt.Println()
		fmt.Println(l10n.T("Prints the settings that are actually used, including default values and the values taken from\n"+
			"the environment (AWS_PROFILE, AWS_REGION, CLOUDSDK_CONFIG, ...), marked with a comment.\n"+
			"Settings written in the file but not listed here (diarization, custom_vocabulary, ...) are printed as they are.",
			"既定値や環境変数（AWS_PROFILE・AWS_REGION・CLOUDSDK_CONFIG など）から決まる値も含めて、実際に使う設定を表示します。\n"+
				"既定値や環境変数から決まった値には、その旨をコメントで付けます。\n"+
				"ここで扱わない設定（diarization・custom_vocabulary など）も、ファイルに書いてあればそのまま表示します。"))
		fmt.Println()
		fs.PrintDefaults()
	}
	profile := fs.String("profile", "", l10n.T("Show only this profile", "このプロファイルだけを表示する"))
	raw := fs.Bool("raw", false, l10n.T("Print the config file as it is", "設定ファイルをそのまま表示する"))
	onlyPath := fs.Bool("path", false, l10n.T("Print only the path of the config file", "設定ファイルのパスだけを表示する"))
	cfgPath := fs.String("config", "", l10n.T("Config file (default: WINCAPPY_CONFIG or %APPDATA%\\wincappy\\config.toml)", "設定ファイル（既定: WINCAPPY_CONFIG か %APPDATA%\\wincappy\\config.toml）"))
	if _, err := parse(fs, args); err != nil {
		return err
	}
	path := configPath(*cfgPath)
	if *onlyPath {
		fmt.Println(path)
		return nil
	}
	if *raw {
		data, err := os.ReadFile(path)
		if os.IsNotExist(err) {
			return core.Usage(l10n.T("No config file found: "+path, "設定ファイルがありません: "+path),
				l10n.T("Create it with `cappy config edit`", "`cappy config edit` で作成できます"))
		}
		if err != nil {
			return core.Usage(l10n.T("Cannot read the config file: "+path+": "+err.Error(), "設定ファイルを読めません: "+path+": "+err.Error()))
		}
		_, err = os.Stdout.Write(data)
		return err
	}
	cfg, err := config.Load(path)
	if err != nil {
		return err
	}
	var doc map[string]any
	if cfg.Exists {
		if data, err := os.ReadFile(path); err == nil {
			doc, _ = configedit.Decode(string(data))
		}
	}
	env := configedit.DetectEnvironment()
	names := configedit.ProfileNames(doc)
	if *profile != "" {
		if _, err := cfg.Profile(*profile); err != nil {
			return err
		}
		names = []string{*profile}
	}
	blocks := []string{strings.Join(configedit.ReportHeader(cfg, env, os.Getenv), "\n")}
	if len(names) == 0 {
		blocks = append(blocks, l10n.T("# No profiles. Create one with `cappy config edit`.", "# プロファイルがありません。`cappy config edit` で作成できます。"))
		// Without a config file, default works with the defaults.
		names = []string{"default"}
	}
	for _, name := range names {
		p, err := cfg.Profile(name)
		if err != nil {
			return err
		}
		blocks = append(blocks, configedit.RenderProfile(p, configedit.ProfileTable(doc, name), env))
	}
	fmt.Println(strings.Join(blocks, "\n\n"))
	return nil
}

func runConfigEdit(ctx context.Context, args []string) error {
	fs := newFlags("config edit", "[--profile <name>]")
	fs.Usage = func() {
		fmt.Println(l10n.T("Usage: ", "使い方: ") + "cappy config edit [--profile <name>]")
		fmt.Println()
		fmt.Println(l10n.T("Choose a profile, then the service to transcribe and summarize with. When you choose Google Cloud, AWS or Azure,\n"+
			"the projects, buckets and models available there are listed so that you can pick one\n"+
			"(Google uses Application Default Credentials and the gcloud configuration in CLOUDSDK_CONFIG or %APPDATA%\\gcloud;\n"+
			"AWS uses the profiles in ~/.aws/config, and AWS_PROFILE / AWS_REGION). Values that are not in a list can be entered directly.\n\n"+
			"Only the settings you change are rewritten; other settings and comments are left as they are\n"+
			"(the previous file is kept as config.toml.bak). Credentials are never written.",
			"プロファイルを選び、文字起こしと要約に使うサービスを選びます。Google Cloud・AWS・Azure を選ぶと、\n"+
				"そこで使えるプロジェクト・バケット・モデルを一覧から選べます\n"+
				"（Google はアプリケーションデフォルト認証情報と、CLOUDSDK_CONFIG または %APPDATA%\\gcloud の gcloud の構成を、\n"+
				"AWS は ~/.aws/config のプロファイルと AWS_PROFILE / AWS_REGION を使います）。一覧にない値は直接入力できます。\n\n"+
				"変更した設定だけを書き換え、ほかの設定やコメントはそのまま残します（元のファイルは config.toml.bak に残します）。\n"+
				"認証情報は書き込みません。"))
		fmt.Println()
		fs.PrintDefaults()
	}
	profile := fs.String("profile", "", l10n.T("Profile to edit (created if it does not exist)", "編集するプロファイル（なければ作成する）"))
	ascii := fs.Bool("ascii", false, l10n.T("Draw the symbols with ASCII (also WINCAPPY_TUI_ASCII=1)", "記号を ASCII で描く（WINCAPPY_TUI_ASCII=1 でも可）"))
	cfgPath := fs.String("config", "", l10n.T("Config file (default: WINCAPPY_CONFIG or %APPDATA%\\wincappy\\config.toml)", "設定ファイル（既定: WINCAPPY_CONFIG か %APPDATA%\\wincappy\\config.toml）"))
	if _, err := parse(fs, args); err != nil {
		return err
	}
	path := configPath(*cfgPath)
	if !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stdout.Fd())) {
		return core.Usage(l10n.T("cappy config edit needs a terminal", "cappy config edit はターミナルで実行してください"),
			l10n.T("Edit "+path+" directly, or see the settings with `cappy config show`", path+" を直接編集するか、`cappy config show` で設定を確認してください"))
	}
	if *profile != "" {
		if problem := configedit.CheckProfileName(*profile); problem != "" {
			return core.Usage(l10n.T("Invalid profile name: "+*profile+" ("+problem+")", "プロファイル名が不正です: "+*profile+"（"+problem+"）"))
		}
	}
	existing := ""
	if data, err := os.ReadFile(path); err == nil {
		existing = string(data)
		// Rewriting a broken file would make it hard to see what is wrong, so it has to be fixed first.
		if _, err := config.Parse(existing, path); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return core.Usage(l10n.T("Cannot read the config file: "+path+": "+err.Error(), "設定ファイルを読めません: "+path+": "+err.Error()))
	}
	env := configedit.DetectEnvironment()
	editor := configedit.NewEditor(existing, path, env, *profile)
	asciiEnv := strings.ToLower(os.Getenv("WINCAPPY_TUI_ASCII"))
	useASCII := *ascii || (asciiEnv != "" && asciiEnv != "0" && asciiEnv != "false" && asciiEnv != "no")
	if err := runEditorScreen(ctx, editor, path, useASCII); err != nil {
		return err
	}
	// The steps to start using the saved profiles.
	for _, d := range editor.Saved {
		fmt.Println()
		fmt.Println(l10n.T("Next steps for profile "+d.Name+":", "プロファイル "+d.Name+" の次の手順:"))
		for i, s := range configedit.NextSteps(d, env) {
			fmt.Printf("  %d. %s\n", i+1, s)
		}
	}
	return nil
}

// runInit is the former `cappy init`, now `cappy config edit`.
func runInit(ctx context.Context, args []string) error {
	fmt.Fprintln(os.Stderr, l10n.T("`cappy init` is now `cappy config edit`.", "`cappy init` は `cappy config edit` になりました。"))
	var rest []string
	for _, a := range args {
		// --force is not needed any more: the editor changes an existing file in place.
		if a != "--force" && a != "-force" {
			rest = append(rest, a)
		}
	}
	return runConfigEdit(ctx, rest)
}

// --- screen ---

var asciiSymbols = strings.NewReplacer("▶", ">", "‹", "<", "›", ">", "✓", "*", "✗", "x", "…", ".",
	"─", "-", "│", "|", "┌", "+", "┐", "+", "└", "+", "┘", "+", "↑", "^", "↓", "v", "←", "<", "→", ">", "—", "-")

func styleCode(s configedit.Style) string {
	switch s {
	case configedit.StyleTitle:
		return "\x1b[1m"
	case configedit.StyleDim:
		return "\x1b[2m"
	case configedit.StyleHeading:
		return "\x1b[1;36m"
	case configedit.StyleSelected:
		return "\x1b[7m"
	case configedit.StyleBox:
		return "\x1b[0m"
	}
	return ""
}

type fetchResult struct {
	key     string
	choices []configedit.Choice
	err     error
}

// runEditorScreen runs the editor on the alternate screen. Keys are read by a goroutine; lists are got by
// goroutines; the editor itself is used only by this function's loop.
func runEditorScreen(ctx context.Context, editor *configedit.Editor, path string, ascii bool) error {
	inFd, outFd := int(os.Stdin.Fd()), int(os.Stdout.Fd())
	state, err := term.MakeRaw(inFd)
	if err != nil {
		return core.Usage(l10n.T("Cannot configure the terminal: "+err.Error(), "端末を設定できません: "+err.Error()))
	}
	restoreVT := enableVirtualTerminal()
	out := os.Stdout
	// The alternate screen, the cursor hidden, no wrapping at the end of a line.
	_, _ = out.WriteString("\x1b[?1049h\x1b[?25l\x1b[?7l")
	defer func() {
		_, _ = out.WriteString("\x1b[0m\x1b[?7h\x1b[?25h\x1b[?1049l")
		restoreVT()
		_ = term.Restore(inFd, state)
	}()

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	input := make(chan []byte, 16)
	go func() {
		buf := make([]byte, 256)
		for {
			n, err := os.Stdin.Read(buf)
			if err != nil {
				close(input)
				return
			}
			b := append([]byte(nil), buf[:n]...)
			select {
			case input <- b:
			case <-ctx.Done():
				return
			}
		}
	}()
	results := make(chan fetchResult, 16)
	var pendingBytes []byte
	escTimer := time.NewTimer(time.Hour)
	escTimer.Stop()
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	last := ""
	width, height := 0, 0

	draw := func() {
		if w, h, err := term.GetSize(outFd); err == nil {
			width, height = w, h
		}
		if width <= 0 || height <= 0 {
			width, height = 80, 24
		}
		lines, row, col := editor.Render(width, height)
		var b strings.Builder
		for i, l := range lines {
			if i >= height {
				break
			}
			b.WriteString("\x1b[" + strconv.Itoa(i+1) + ";1H\x1b[0m")
			for _, s := range l.Segments {
				text := s.Text
				if ascii {
					text = asciiSymbols.Replace(text)
				}
				b.WriteString("\x1b[0m" + styleCode(s.Style) + text)
			}
			b.WriteString("\x1b[0m")
		}
		if row >= 0 && row < height {
			b.WriteString("\x1b[" + strconv.Itoa(row+1) + ";" + strconv.Itoa(min(width, col+1)) + "H\x1b[?25h")
		} else {
			b.WriteString("\x1b[?25l")
		}
		frame := b.String()
		if frame != last {
			_, _ = out.WriteString(frame)
			last = frame
		}
	}
	startLoads := func() {
		for {
			req, ok := editor.PendingLoad()
			if !ok {
				return
			}
			go func(req configedit.ListRequest) {
				fctx, fcancel := context.WithTimeout(ctx, 90*time.Second)
				defer fcancel()
				choices, err := configedit.Fetch(fctx, req)
				select {
				case results <- fetchResult{req.Key(), choices, err}:
				case <-ctx.Done():
				}
			}(req)
		}
	}
	apply := func(a configedit.Action) bool {
		switch a.Kind {
		case configedit.ActQuit:
			return true
		case configedit.ActSave:
			backup, err := saveConfig(path, a.Text)
			if err != nil {
				editor.DidFailSave(err.Error())
			} else {
				editor.DidSave(backup)
			}
		}
		return false
	}
	handle := func(final bool) bool {
		keys, rest := configedit.ParseInput(pendingBytes, final)
		pendingBytes = rest
		for _, k := range keys {
			if apply(editor.Handle(k)) {
				return true
			}
		}
		if len(pendingBytes) > 0 {
			escTimer.Reset(50 * time.Millisecond)
		}
		return false
	}

	startLoads()
	draw()
	for {
		select {
		case <-ctx.Done():
			return nil
		case b, ok := <-input:
			if !ok {
				return nil
			}
			escTimer.Stop()
			pendingBytes = append(pendingBytes, b...)
			if handle(false) {
				return nil
			}
		case <-escTimer.C:
			if handle(true) {
				return nil
			}
		case r := <-results:
			editor.SetList(r.key, r.choices, r.err)
		case <-tick.C:
		}
		startLoads()
		draw()
	}
}

// saveConfig writes the config file, keeping the previous one as config.toml.bak. It returns the backup path ("" when
// there was no file).
func saveConfig(path, text string) (string, error) {
	if err := core.CreatePrivateDir(filepath.Dir(path)); err != nil {
		return "", core.IO(l10n.T("Cannot create the folder: "+err.Error(), "フォルダーを作成できません: "+err.Error()))
	}
	backup := ""
	if old, err := os.ReadFile(path); err == nil {
		backup = path + ".bak"
		if err := core.WriteFileAtomic(backup, old); err != nil {
			return "", core.IO(l10n.T("Cannot write "+backup+": "+err.Error(), backup+" を書き込めません: "+err.Error()))
		}
	}
	if err := core.WriteFileAtomic(path, []byte(text)); err != nil {
		return "", core.IO(l10n.T("Cannot write the config file: "+err.Error(), "設定ファイルを書き込めません: "+err.Error()))
	}
	return backup, nil
}
