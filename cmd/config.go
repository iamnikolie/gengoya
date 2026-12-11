package cmd

import (
	"bufio"
	"fmt"
	"os"
	"strings"

	"github.com/iamnikolie/gengoya/internal/config"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

var configCmd = &cobra.Command{
	Use:   "config",
	Short: "Manage gengoya profile config",
}

var configInitCmd = &cobra.Command{
	Use:   "init",
	Short: "Write provider keys and defaults for a profile",
	RunE: func(cmd *cobra.Command, args []string) error {
		r := bufio.NewReader(os.Stdin)

		fmt.Print("Default provider [openai|gemini]: ")
		provider, _ := r.ReadString('\n')
		provider = strings.TrimSpace(provider)
		if provider == "" {
			provider = "openai"
		}
		if provider != "openai" && provider != "gemini" {
			return fmt.Errorf("default provider must be openai or gemini")
		}

		openaiKey := readSecret(r, "OpenAI API key (blank = skip): ")
		geminiKey := readSecret(r, "Gemini API key (blank = skip): ")
		runwayKey := readSecret(r, "Runway API key, video only (blank = skip): ")

		fmt.Print("Default model alias (blank = registry default): ")
		model, _ := r.ReadString('\n')
		model = strings.TrimSpace(model)

		cfg := &config.Config{
			DefaultProvider: provider,
			DefaultModel:    model,
			Providers:       map[string]config.ProviderKeys{},
		}
		if openaiKey != "" {
			cfg.Providers["openai"] = config.ProviderKeys{APIKey: openaiKey}
		}
		if geminiKey != "" {
			cfg.Providers["gemini"] = config.ProviderKeys{APIKey: geminiKey}
		}
		if runwayKey != "" {
			cfg.Providers["runway"] = config.ProviderKeys{APIKey: runwayKey}
		}

		if err := config.Save(cfg, profile); err != nil {
			return err
		}
		dir, _ := config.ProfileDir(profile)
		fmt.Fprintf(os.Stderr, "Saved to %s/config.yaml\n", dir)
		return nil
	},
}

var configShowCmd = &cobra.Command{
	Use:   "show",
	Short: "Show profile defaults and masked key state",
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, err := config.Load(profile)
		if err != nil {
			return err
		}
		fmt.Printf("profile: %s\n", profile)
		fmt.Printf("default_provider: %s\n", cfg.DefaultProvider)
		if cfg.DefaultModel != "" {
			fmt.Printf("default_model: %s\n", cfg.DefaultModel)
		} else {
			fmt.Printf("default_model: (registry default)\n")
		}
		for _, p := range keyProviders {
			key := cfg.APIKey(p)
			if key == "" {
				fmt.Printf("%s: (no key)\n", p)
			} else {
				fmt.Printf("%s: %s\n", p, maskKey(key))
			}
		}
		return nil
	},
}

// keyProviders are the providers `config show` lists keys for.
var keyProviders = []string{"openai", "gemini", "runway"}

// readSecret prompts for a key without echoing it when stdin is a terminal, so
// it stays out of scrollback and screen recordings; piped input is read as a
// plain line.
func readSecret(r *bufio.Reader, prompt string) string {
	fmt.Print(prompt)
	if fd := int(os.Stdin.Fd()); r.Buffered() == 0 && term.IsTerminal(fd) {
		b, err := term.ReadPassword(fd)
		fmt.Println()
		if err == nil {
			return strings.TrimSpace(string(b))
		}
	}
	line, _ := r.ReadString('\n')
	return strings.TrimSpace(line)
}

func maskKey(key string) string {
	if len(key) <= 4 {
		return "***"
	}
	prefix := key
	if len(prefix) > 3 {
		prefix = key[:3]
	}
	// Prefer sk-…last4 style for OpenAI-like keys.
	if strings.HasPrefix(key, "sk-") {
		return "sk-…" + key[len(key)-4:]
	}
	return prefix + "…" + key[len(key)-4:]
}

func init() {
	configCmd.AddCommand(configInitCmd, configShowCmd)
	rootCmd.AddCommand(configCmd)
}
