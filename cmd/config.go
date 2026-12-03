package cmd

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

const (
	configKeyAccessKey = "accesskey"
	configKeySecretKey = "secretkey"
)

func GetConfigValue(key string) string {
	return viper.GetString(key)
}

func writeConfigSecure() error {
	if err := viper.WriteConfig(); err != nil {
		return err
	}
	if path := viper.ConfigFileUsed(); path != "" {
		return os.Chmod(path, 0600)
	}
	return nil
}

func UpdateConfigValue(key, value string) error {
	viper.Set(key, value)
	if err := writeConfigSecure(); err != nil {
		return fmt.Errorf("failed to write config: %w", err)
	}
	return nil
}

// formatConfigValue formats a config key-value pair for display.
// If value is empty, displays the fallback message instead.
func formatConfigValue(label, value, fallback string) string {
	if value != "" {
		return fmt.Sprintf("  %-12s %s\n", label+":", value)
	}
	return fmt.Sprintf("  %-12s %s\n", label+":", fallback)
}

func maskCredential(value string) string {
	if value == "" {
		return ""
	}
	if len(value) <= 4 {
		return "****"
	}
	return "****" + value[len(value)-4:]
}

var configCmd = &cobra.Command{
	Use:   "config",
	Short: "Set or get configuration values",
	Long: `Manage go-dci configuration (DCI API credentials). Config is stored at
$XDG_CONFIG_HOME/go-dci/config.yaml (default: ~/.config/go-dci/config.yaml).

Credentials can also be provided via environment variables:
  GO_DCI_ACCESSKEY and GO_DCI_SECRETKEY`,
	Example: `  dci config set --accesskey <key> --secretkey <secret>
  dci config view
  dci config unset --key accesskey`,
}

var setCmd = &cobra.Command{
	Use:   "set",
	Short: "Set a key value pair to the configuration",
	Long: `Store DCI API credentials in the go-dci config file.
At least one of --accesskey or --secretkey is required.`,
	Example: `  dci config set --accesskey myaccesskey --secretkey mysecretkey`,
	RunE: func(cmd *cobra.Command, args []string) error {
		accesskey, _ := cmd.Flags().GetString(configKeyAccessKey)
		secretkey, _ := cmd.Flags().GetString(configKeySecretKey)

		if accesskey == "" && secretkey == "" {
			return fmt.Errorf("no credentials provided: pass --accesskey and/or --secretkey")
		}

		if accesskey != "" {
			if err := UpdateConfigValue(configKeyAccessKey, accesskey); err != nil {
				return fmt.Errorf("setting accesskey: %w", err)
			}
			printStatus("Access key updated successfully")
		}

		if secretkey != "" {
			if err := UpdateConfigValue(configKeySecretKey, secretkey); err != nil {
				return fmt.Errorf("setting secretkey: %w", err)
			}
			printStatus("Secret key updated successfully")
		}

		return nil
	},
}

var unsetCmd = &cobra.Command{
	Use:   "unset",
	Short: "Unset a key value pair from the configuration",
	Long:  `Remove a configuration key (e.g., accesskey or secretkey) from the go-dci config file.`,
	Example: `  dci config unset --key accesskey
  dci config unset --key secretkey`,
	RunE: func(cmd *cobra.Command, args []string) error {
		key, _ := cmd.Flags().GetString("key")

		if !viper.IsSet(key) {
			fmt.Printf("Key '%s' does not exist in configuration\n", key)
			return nil
		}

		viper.Set(key, nil)
		if err := writeConfigSecure(); err != nil {
			return fmt.Errorf("writing config: %w", err)
		}
		fmt.Printf("Unset key '%s' from configuration\n", key)

		return nil
	},
}

var viewCmd = &cobra.Command{
	Use:     "view",
	Short:   "View the configuration",
	Long:    `Display the current go-dci configuration. Credential values are masked, showing only the last 4 characters.`,
	Example: `  dci config view`,
	RunE: func(cmd *cobra.Command, args []string) error {
		fmt.Println("Configuration:")

		accessKey := GetConfigValue(configKeyAccessKey)
		fmt.Print(formatConfigValue("Access Key", maskCredential(accessKey), "(not set)"))

		secretKey := GetConfigValue(configKeySecretKey)
		fmt.Print(formatConfigValue("Secret Key", maskCredential(secretKey), "(not set)"))

		configFile := viper.ConfigFileUsed()
		fmt.Print(formatConfigValue("Config File", configFile, "(not set)"))

		return nil
	},
}

func init() {
	// Add flags to the commands
	setCmd.PersistentFlags().StringP("accesskey", "a", "", "The access key to set in the configuration.")
	setCmd.PersistentFlags().StringP("secretkey", "s", "", "The secret key to set in the configuration.")

	unsetCmd.PersistentFlags().StringP("key", "k", "", "The key to unset from the configuration (e.g., accesskey, secretkey)")
	_ = unsetCmd.MarkPersistentFlagRequired("key")

	configCmd.AddCommand(setCmd)
	configCmd.AddCommand(unsetCmd)
	configCmd.AddCommand(viewCmd)

	// Add config to root command
	rootCmd.AddCommand(configCmd)
}
