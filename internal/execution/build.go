package execution

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"quant-openbot-bot/internal/config"
	"quant-openbot-bot/internal/venues"
	"quant-openbot-bot/internal/venues/lighter"
	"quant-openbot-bot/internal/venues/okx"
)

// Build returns nil for paper mode. Authenticated modes require an owner-only
// credential file; no credential is ever read from the environment text.
func Build(c config.Config) (venues.Venue, error) {
	if c.ExecutionMode == "" || c.ExecutionMode == "paper" {
		return nil, nil
	}
	info, err := os.Stat(c.CredentialsFile)
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("credential file must be a regular file")
	}
	if info.Mode().Perm()&0077 != 0 {
		return nil, errors.New("credential file must be owner-only (0600)")
	}
	data, err := os.ReadFile(c.CredentialsFile)
	if err != nil {
		return nil, errors.New("cannot read credential file")
	}
	switch c.ExecutionMode {
	case "okx-demo":
		var creds okx.Credentials
		if err := json.Unmarshal(data, &creds); err != nil || creds.APIKey == "" || creds.Secret == "" || creds.Passphrase == "" {
			return nil, errors.New("invalid OKX credential file")
		}
		return okx.NewDemo(creds), nil
	case "lighter-testnet":
		var creds lighter.Credentials
		if err := json.Unmarshal(data, &creds); err != nil || creds.PrivateKey == "" || creds.AccountIndex <= 0 {
			return nil, errors.New("invalid Lighter credential file")
		}
		v, err := lighter.NewTestnet(creds)
		if err != nil {
			return nil, err
		}
		return v, nil
	default:
		return nil, fmt.Errorf("unsupported execution mode %q", c.ExecutionMode)
	}
}
