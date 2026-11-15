package cli

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/meanshe/gdb-mcp/internal/config"
)

// newTokenCommand 构造 token 子命令。
//
// 路径优先级（四级，与 ssh-mcp 一致）：
//
//	--path > GDB_MCP_TOKEN_FILE 环境变量 > 配置文件里的 GDB_MCP_TOKEN_FILE > ~/.config/gdb-mcp/token
func newTokenCommand(gf *globalFlags) *cobra.Command {
	var (
		path   string
		show   bool
		rotate bool
		force  bool
	)

	cmd := &cobra.Command{
		Use:   "token",
		Short: "生成 MCP 访问 token",
		Long: `管理 Streamable HTTP 传输的 Bearer token。

  gdb-mcp token            # 复用已有 token，没有则生成
  gdb-mcp token --show     # 只打印当前 token，不生成
  gdb-mcp token --rotate   # 强制轮换，旧 token 立即失效`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			resolved := resolveTokenPath(path, gf.configFile)

			if show {
				tok, err := ReadToken(resolved)
				if err != nil {
					return err
				}
				if tok == "" {
					return fmt.Errorf("token 文件 %s 不存在，先运行 gdb-mcp token 生成", resolved)
				}
				cmd.Println(tok)
				return nil
			}

			if rotate || force {
				tok, err := RotateToken(resolved)
				if err != nil {
					return err
				}
				cmd.Println(tok)
				fmt.Fprintf(os.Stderr, "token 已轮换并写入 %s\n", resolved)
				return nil
			}

			tok, err := EnsureToken(resolved)
			if err != nil {
				return err
			}
			cmd.Println(tok)
			return nil
		},
	}

	cmd.Flags().StringVar(&path, "path", "", "token 文件路径（默认四级优先级解析）")
	cmd.Flags().BoolVar(&show, "show", false, "只打印当前 token，不生成")
	cmd.Flags().BoolVar(&rotate, "rotate", false, "强制轮换 token")
	cmd.Flags().BoolVar(&force, "force", false, "等价于 --rotate")
	return cmd
}

// resolveTokenPath 按四级优先级解析 token 文件路径。
func resolveTokenPath(flagPath, configPath string) string {
	if flagPath != "" {
		return flagPath
	}
	if v := os.Getenv("GDB_MCP_TOKEN_FILE"); v != "" {
		return v
	}
	if v, ok := config.LookupFileValue(configPath, "GDB_MCP_TOKEN_FILE"); ok && v != "" {
		return v
	}
	return DefaultTokenPath()
}
