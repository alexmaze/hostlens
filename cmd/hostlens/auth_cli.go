package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"
	"hostlens/internal/auth"
	"hostlens/internal/config"
)

func runAuthCLI(defaultCfgPath string, args []string) int {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		printAuthUsage()
		return 0
	}

	sub := strings.ToLower(strings.TrimSpace(args[0]))
	fs := flag.NewFlagSet("auth "+sub, flag.ContinueOnError)
	cfgPath := fs.String("config", defaultCfgPath, "path to config.yaml")
	usernameFlag := fs.String("username", "", "admin username (for init)")
	forceFlag := fs.Bool("force", false, "overwrite existing admin account (for init)")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "加载配置失败 (%s): %v\n", *cfgPath, err)
		return 1
	}

	store, err := auth.NewStore(cfg.DataDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "初始化认证存储失败 (%s): %v\n", cfg.DataDir, err)
		return 1
	}

	switch sub {
	case "status":
		init, user, totp, rem := store.StatusInfo()
		if !init {
			fmt.Printf("状态: 未初始化 (data_dir=%s)\n", cfg.DataDir)
			fmt.Println("请运行: hostlens auth init")
			return 0
		}
		fmt.Printf("状态: 已初始化 (data_dir=%s)\n", cfg.DataDir)
		fmt.Printf("管理员: %s\n", user)
		fmt.Printf("2FA (TOTP): %v\n", totp)
		fmt.Printf("剩余恢复码: %d\n", rem)
		fmt.Printf("活跃会话数: %d\n", len(store.ListSessions("")))
		return 0

	case "init":
		if store.IsInitialized() && !*forceFlag {
			fmt.Fprintln(os.Stderr, "管理员账号已存在。如需重置密码请运行 `hostlens auth reset-password`，或使用 `-force` 强制重新初始化。")
			return 1
		}
		reader := bufio.NewReader(os.Stdin)
		username := strings.TrimSpace(*usernameFlag)
		if username == "" {
			u, err := promptLine(reader, "请输入管理员用户名 [admin]: ")
			if err != nil {
				fmt.Fprintf(os.Stderr, "读取用户名失败: %v\n", err)
				return 1
			}
			if u == "" {
				u = "admin"
			}
			username = u
		}
		if _, err := auth.ValidateUsername(username); err != nil {
			fmt.Fprintf(os.Stderr, "用户名无效: %v\n", err)
			return 1
		}
		pass, err := promptPasswordConfirmed(reader, "请输入管理员密码（至少 8 位）: ", "请再次确认密码: ")
		if err != nil {
			fmt.Fprintf(os.Stderr, "%v\n", err)
			return 1
		}
		if err := store.InitAdmin(username, pass, *forceFlag); err != nil {
			fmt.Fprintf(os.Stderr, "初始化失败: %v\n", err)
			return 1
		}
		fmt.Printf("管理员账号「%s」初始化成功！(凭据已保存至 %s/auth.json)\n", username, cfg.DataDir)
		fmt.Println("首次登录 Web 控制台时将引导完成强制 TOTP 2FA 绑定并生成一次性恢复码。")
		return 0

	case "reset-password":
		if !store.IsInitialized() {
			fmt.Fprintln(os.Stderr, "管理员账号尚未初始化，请先运行 `hostlens auth init`。")
			return 1
		}
		reader := bufio.NewReader(os.Stdin)
		pass, err := promptPasswordConfirmed(reader, "请输入新密码（至少 8 位）: ", "请再次确认新密码: ")
		if err != nil {
			fmt.Fprintf(os.Stderr, "%v\n", err)
			return 1
		}
		if err := store.ResetPasswordCLI(pass); err != nil {
			fmt.Fprintf(os.Stderr, "重置密码失败: %v\n", err)
			return 1
		}
		fmt.Println("管理员密码已重置，所有历史活跃会话已强制注销。")
		return 0

	case "reset-2fa":
		if !store.IsInitialized() {
			fmt.Fprintln(os.Stderr, "管理员账号尚未初始化，请先运行 `hostlens auth init`。")
			return 1
		}
		if err := store.Reset2FACLI(); err != nil {
			fmt.Fprintf(os.Stderr, "重置 2FA 失败: %v\n", err)
			return 1
		}
		fmt.Println("已清除 TOTP 密钥与恢复码，并注销全部历史会话。下次登录 Web 时将强制重新绑定 2FA。")
		return 0

	case "revoke-sessions":
		n, err := store.RevokeAllSessionsCLI()
		if err != nil {
			fmt.Fprintf(os.Stderr, "注销会话失败: %v\n", err)
			return 1
		}
		fmt.Printf("已注销全部 %d 个活跃会话。\n", n)
		return 0

	default:
		fmt.Fprintf(os.Stderr, "未知子命令: auth %s\n\n", sub)
		printAuthUsage()
		return 2
	}
}

func printAuthUsage() {
	fmt.Println("用法: hostlens [-config config.yaml] auth <subcommand> [options]")
	fmt.Println()
	fmt.Println("子命令:")
	fmt.Println("  init              初始化管理员账号与密码（支持 -username / -force）")
	fmt.Println("  reset-password    重置管理员密码并注销全部会话")
	fmt.Println("  reset-2fa         清除 2FA 绑定与恢复码并注销全部会话（应急恢复）")
	fmt.Println("  revoke-sessions   一键注销所有已登录设备会话")
	fmt.Println("  status            查看当前认证与会话状态")
}

func promptLine(r *bufio.Reader, prompt string) (string, error) {
	fmt.Fprint(os.Stdout, prompt)
	line, err := r.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	return strings.TrimSpace(line), nil
}

func promptSecret(r *bufio.Reader, prompt string) (string, error) {
	fmt.Fprint(os.Stdout, prompt)
	fd := int(os.Stdin.Fd())
	if term.IsTerminal(fd) {
		b, err := term.ReadPassword(fd)
		fmt.Fprintln(os.Stdout)
		if err != nil {
			return "", err
		}
		return string(b), nil
	}
	line, err := r.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}

func promptPasswordConfirmed(r *bufio.Reader, prompt1, prompt2 string) (string, error) {
	p1, err := promptSecret(r, prompt1)
	if err != nil {
		return "", fmt.Errorf("读取密码失败: %w", err)
	}
	if err := auth.ValidatePasswordPolicy(p1); err != nil {
		return "", err
	}
	p2, err := promptSecret(r, prompt2)
	if err != nil {
		return "", fmt.Errorf("读取确认密码失败: %w", err)
	}
	if p1 != p2 {
		return "", errors.New("两次输入的密码不一致")
	}
	return p1, nil
}
