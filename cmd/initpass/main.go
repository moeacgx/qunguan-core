package main

import (
	"fmt"
	"os"
	"strings"
	"syscall"

	"golang.org/x/term"
	"qunguan/internal/config"
	"qunguan/internal/owner"
	"qunguan/internal/store"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "--help" {
		fmt.Println("initpass - 通过控制台初始化所有者密码（无回显）")
		fmt.Println("")
		fmt.Println("用法:")
		fmt.Println("  ./initpass")
		fmt.Println("")
		fmt.Println("环境变量:")
		fmt.Println("  QG_DATA_FILE - 数据文件路径（默认: data/state.json）")
		fmt.Println("")
		fmt.Println("密码要求:")
		fmt.Println("  - 至少 12 个字符")
		fmt.Println("  - 必须包含大小写字母、数字和特殊字符")
		fmt.Println("")
		fmt.Println("注意:")
		fmt.Println("  - 仅用于首次设置密码")
		fmt.Println("  - 如果已设置密码，将被拒绝")
		fmt.Println("  - 密码输入时不会显示在屏幕上")
		os.Exit(0)
	}

	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "配置加载失败: %v\n", err)
		os.Exit(1)
	}

	st, err := store.Open(cfg.DataFile)
	if err != nil {
		fmt.Fprintf(os.Stderr, "数据文件打开失败: %v\n", err)
		os.Exit(1)
	}

	// Check if already configured
	creds := st.OwnerCredentials()
	if creds != nil && creds.PasswordHash != "" {
		fmt.Fprintln(os.Stderr, "错误: 所有者密码已设置，无法重复初始化")
		fmt.Fprintln(os.Stderr, "如需重置密码，请手动编辑数据文件或删除后重新初始化")
		os.Exit(1)
	}

	// Prompt for password
	fmt.Println("=== 初始化所有者密码 ===")
	fmt.Println("")
	fmt.Println("密码要求：")
	fmt.Println("  - 至少 12 个字符")
	fmt.Println("  - 必须包含大小写字母")
	fmt.Println("  - 必须包含数字")
	fmt.Println("  - 必须包含特殊字符")
	fmt.Println("")

	password, err := readPassword("请输入新密码: ")
	if err != nil {
		fmt.Fprintf(os.Stderr, "\n读取密码失败: %v\n", err)
		os.Exit(1)
	}

	confirm, err := readPassword("确认密码: ")
	if err != nil {
		fmt.Fprintf(os.Stderr, "\n读取确认密码失败: %v\n", err)
		os.Exit(1)
	}

	if password != confirm {
		fmt.Fprintln(os.Stderr, "\n错误: 两次输入的密码不一致")
		os.Exit(1)
	}

	// Initialize password
	auth := owner.New(creds)
	newCreds, err := auth.InitPassword(password)
	if err != nil {
		fmt.Fprintf(os.Stderr, "\n密码初始化失败: %v\n", err)
		os.Exit(1)
	}

	// Save to store
	if err := st.PutOwnerCredentials(newCreds); err != nil {
		fmt.Fprintf(os.Stderr, "\n保存密码失败: %v\n", err)
		os.Exit(1)
	}

	fmt.Println("\n✓ 所有者密码已成功设置")
	fmt.Println("")
	fmt.Println("现在可以通过 Web 界面使用此密码登录并管理 Bot Token")
}

func readPassword(prompt string) (string, error) {
	fmt.Print(prompt)

	// Try to read from terminal with no echo
	if term.IsTerminal(int(syscall.Stdin)) {
		bytePassword, err := term.ReadPassword(int(syscall.Stdin))
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(string(bytePassword)), nil
	}

	// Fallback: read from stdin (for non-terminal contexts like pipes)
	// Create a persistent reader at package level would be better,
	// but for simplicity, read directly from stdin
	var line string
	_, err := fmt.Fscanln(os.Stdin, &line)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(line), nil
}
