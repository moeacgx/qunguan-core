package main

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"qunguan/internal/config"
	"qunguan/internal/owner"
	"qunguan/internal/store"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "--help" {
		fmt.Println("genactivation - 生成首次设置激活码")
		fmt.Println("")
		fmt.Println("用法:")
		fmt.Println("  ./genactivation [有效时长（小时）]")
		fmt.Println("")
		fmt.Println("环境变量:")
		fmt.Println("  QG_DATA_FILE - 数据文件路径（默认: data/state.json）")
		fmt.Println("")
		fmt.Println("说明:")
		fmt.Println("  - 生成高熵（256位）一次性激活码")
		fmt.Println("  - 激活码保存到 data/activation.txt（受 Windows ACL 保护）")
		fmt.Println("  - 默认有效期 24 小时")
		fmt.Println("  - 只能在管理员密码未设置时生成")
		fmt.Println("  - 激活码使用后立即失效")
		fmt.Println("")
		fmt.Println("安全:")
		fmt.Println("  - 激活码不出现在日志、URL、命令参数")
		fmt.Println("  - 文件仅限当前 Windows 用户读取")
		fmt.Println("  - 通过受控私有渠道交付给部署者")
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

	// Check if owner password is already set
	creds := st.OwnerCredentials()
	if creds != nil && creds.PasswordHash != "" {
		fmt.Fprintln(os.Stderr, "错误: 管理员密码已设置，无需生成激活码")
		fmt.Fprintln(os.Stderr, "激活码仅用于首次设置")
		os.Exit(1)
	}

	// Check if activation code already exists and is valid
	existingState := st.ActivationState()
	if existingState != nil && !existingState.Used && time.Now().Before(existingState.ExpiresAt) {
		fmt.Fprintln(os.Stderr, "警告: 已存在有效的激活码")
		fmt.Fprintf(os.Stderr, "创建时间: %s\n", existingState.CreatedAt.Local().Format("2006-01-02 15:04:05"))
		fmt.Fprintf(os.Stderr, "过期时间: %s\n", existingState.ExpiresAt.Local().Format("2006-01-02 15:04:05"))
		fmt.Fprintln(os.Stderr, "")
		fmt.Fprint(os.Stderr, "是否覆盖？继续将使旧激活码失效 [y/N]: ")

		var response string
		fmt.Fscanln(os.Stdin, &response)
		if response != "y" && response != "Y" {
			fmt.Fprintln(os.Stderr, "取消生成")
			os.Exit(0)
		}
	}

	// Parse duration from command line (default 24 hours)
	validHours := 24
	if len(os.Args) > 1 {
		if _, err := fmt.Sscanf(os.Args[1], "%d", &validHours); err != nil || validHours < 1 || validHours > 168 {
			fmt.Fprintln(os.Stderr, "错误: 有效时长必须是 1-168 小时之间的整数")
			os.Exit(1)
		}
	}

	// Generate activation code
	activationState, err := owner.GenerateActivationCode(time.Duration(validHours) * time.Hour)
	if err != nil {
		fmt.Fprintf(os.Stderr, "生成激活码失败: %v\n", err)
		os.Exit(1)
	}

	// Persist to store
	if err := st.PutActivationState(activationState); err != nil {
		fmt.Fprintf(os.Stderr, "保存激活码状态失败: %v\n", err)
		os.Exit(1)
	}

	// Write activation code to secure file (Windows ACL protected)
	dataDir := filepath.Dir(cfg.DataFile)
	activationFile := filepath.Join(dataDir, "activation.txt")

	content := fmt.Sprintf("群管首次设置激活码\n生成时间: %s\n过期时间: %s\n有效期: %d 小时\n\n激活码:\n%s\n\n安全提示:\n- 此激活码仅可使用一次\n- 首次设置必须在本机完成\n- 使用后请删除此文件\n- 请勿通过公开渠道传输\n",
		activationState.CreatedAt.Local().Format("2006-01-02 15:04:05"),
		activationState.ExpiresAt.Local().Format("2006-01-02 15:04:05"),
		validHours,
		activationState.Code,
	)

	// Write with restrictive permissions (0600 on Unix, relies on Windows ACL)
	if err := os.WriteFile(activationFile, []byte(content), 0600); err != nil {
		fmt.Fprintf(os.Stderr, "写入激活码文件失败: %v\n", err)
		os.Exit(1)
	}

	fmt.Println("✓ 激活码已生成")
	fmt.Println("")
	fmt.Printf("激活码文件: %s\n", activationFile)
	fmt.Printf("有效期: %d 小时\n", validHours)
	fmt.Printf("过期时间: %s\n", activationState.ExpiresAt.Local().Format("2006-01-02 15:04:05"))
	fmt.Println("")
	fmt.Println("安全提示:")
	fmt.Println("  - 激活码已保存到受 ACL 保护的本地文件")
	fmt.Println("  - 仅限当前 Windows 用户读取")
	fmt.Println("  - 请通过受控私有渠道交付给部署者")
	fmt.Println("  - 首次设置完成后请删除此文件")
	fmt.Println("  - 激活码使用后立即失效")
}
