package launcher

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

const rememberPwFile = "remember_pw.dat"

type rememberedPassword struct {
	Enabled  bool   `json:"enabled"`
	Account  string `json:"account"`
	Password string `json:"password"`
}

func rememberPwPath(dataDir string) string {
	return filepath.Join(dataDir, rememberPwFile)
}

func loadRememberedPassword(dataDir string) (rememberedPassword, bool) {
	if dataDir == "" {
		return rememberedPassword{}, false
	}
	raw, err := os.ReadFile(rememberPwPath(dataDir))
	if err != nil || len(raw) == 0 {
		return rememberedPassword{}, false
	}
	plain, err := unprotectLocalBytes(raw)
	if err != nil || len(plain) == 0 {
		return rememberedPassword{}, false
	}
	var rp rememberedPassword
	if err := json.Unmarshal(plain, &rp); err != nil {
		return rememberedPassword{}, false
	}
	if !rp.Enabled || rp.Password == "" {
		return rememberedPassword{}, false
	}
	return rp, true
}

func saveRememberedPassword(dataDir, account, password string) error {
	if dataDir == "" || password == "" {
		return nil
	}
	plain, err := json.Marshal(rememberedPassword{
		Enabled:  true,
		Account:  account,
		Password: password,
	})
	if err != nil {
		return err
	}
	enc, err := protectLocalBytes(plain)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return err
	}
	p := rememberPwPath(dataDir)
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, enc, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

func clearRememberedPassword(dataDir string) {
	if dataDir == "" {
		return
	}
	_ = os.Remove(rememberPwPath(dataDir))
}

// UpdateRememberedPassword refreshes the stored password if "Remember Password" is enabled.
func UpdateRememberedPassword(dataDir, account, newPassword string) {
	updateRememberedPassword(dataDir, account, newPassword)
}

// UpdateRememberedAccount updates the stored account name if "Remember Password" is enabled.
func UpdateRememberedAccount(dataDir, newAccount string) {
	updateRememberedAccount(dataDir, newAccount)
}

// updateRememberedPassword refreshes the stored password if "Remember Password" is enabled.
func updateRememberedPassword(dataDir, account, newPassword string) {
	if dataDir == "" || newPassword == "" {
		return
	}
	rp, ok := loadRememberedPassword(dataDir)
	if !ok {
		return
	}
	if account != "" {
		rp.Account = account
	}
	_ = saveRememberedPassword(dataDir, rp.Account, newPassword)
}

// updateRememberedAccount updates the stored account name if "Remember Password" is enabled.
func updateRememberedAccount(dataDir, newAccount string) {
	if dataDir == "" || newAccount == "" {
		return
	}
	rp, ok := loadRememberedPassword(dataDir)
	if !ok {
		return
	}
	_ = saveRememberedPassword(dataDir, newAccount, rp.Password)
}

// clearRememberedIfDifferent clears any saved password belonging to a different account.
func clearRememberedIfDifferent(dataDir, account string) {
	if dataDir == "" || account == "" {
		return
	}
	rp, ok := loadRememberedPassword(dataDir)
	if !ok {
		return
	}
	if rp.Account != "" && !strings.EqualFold(rp.Account, account) {
		clearRememberedPassword(dataDir)
	}
}
