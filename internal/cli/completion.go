package cli

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"
)

func newCompletionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "completion [bash|zsh|fish]",
		Short: "输出 shell 补全脚本（bash/zsh/fish）",
		Long: `输出 shell 补全脚本：

  source <(ssh-ecm completion bash)   # 写入 ~/.bashrc
  source <(ssh-ecm completion zsh)    # 写入 ~/.zshrc
  ssh-ecm completion fish > ~/.config/fish/completions/ssh-ecm.fish
`,
		Args:      cobra.ExactArgs(1),
		ValidArgs: []string{"bash", "zsh", "fish"},
		RunE: func(cmd *cobra.Command, args []string) error {
			switch args[0] {
			case "bash":
				return cmd.Root().GenBashCompletion(os.Stdout)
			case "zsh":
				return cmd.Root().GenZshCompletion(os.Stdout)
			case "fish":
				return cmd.Root().GenFishCompletion(os.Stdout, true)
			default:
				return fmt.Errorf("不支持的 shell %q（可用：bash/zsh/fish）", args[0])
			}
		},
	}
}
