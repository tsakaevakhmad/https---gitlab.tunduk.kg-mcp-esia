package config

import (
	"strings"
	"testing"
)

func valid() Config {
	return Config{PlatformKey: strings.Repeat("k", 32), JWKSURL: "https://ai.kyzmat.kg/.well-known/jwks.json",
		Issuer: "kyzmat-ai", AllowedRoles: []string{"5"}, UserMode: UserOpen,
		ESIAURL: "https://esi.example.kg", ESIAAPIPath: "/Grafana/api/v1", ESIATokenURL: "https://esi.example.kg/connect/token",
		ESIAClientID: "mcp", ESIAClientSecret: "secret", ESIAScope: "statistics_api IdentityServerApi"}
}

func TestValidate(t *testing.T) {
	if c := valid(); c.Validate() != nil {
		t.Fatal(c.Validate())
	}
	for name, change := range map[string]func(*Config){
		"короткий ключ платформы": func(c *Config) { c.PlatformKey = "short" },
		"без JWKS":              func(c *Config) { c.JWKSURL = "" },
		"JWKS не http":          func(c *Config) { c.JWKSURL = "file:///etc/passwd" },
		"без ролей":             func(c *Config) { c.AllowedRoles = nil },
		"роль не число":         func(c *Config) { c.AllowedRoles = []string{"admin"} },
		"* вместе с id":         func(c *Config) { c.AllowedRoles = []string{"*", "5"} },
		"неизвестный USER_MODE": func(c *Config) { c.UserMode = "all" },
		"linked для ЕСИ":        func(c *Config) { c.UserMode = UserLinked },
		"без ESIA_URL":          func(c *Config) { c.ESIAURL = "" },
		"ESIA_URL не http":      func(c *Config) { c.ESIAURL = "esi.example.kg" },
		"без client_id":         func(c *Config) { c.ESIAClientID = "" },
		"без client_secret":     func(c *Config) { c.ESIAClientSecret = "" },
		"без scope":             func(c *Config) { c.ESIAScope = " " },
		"путь API без /":        func(c *Config) { c.ESIAAPIPath = "Grafana" },
	} {
		c := valid()
		change(&c)
		if c.Validate() == nil {
			t.Errorf("%s: принято", name)
		}
	}
}

func TestRoleAllowed(t *testing.T) {
	c := valid()
	c.AllowedRoles = []string{"5", "6"}
	if !c.RoleAllowed("5") || c.RoleAllowed("3") || c.RoleAllowed("") {
		t.Fatal("список ролей")
	}
	c.AllowedRoles = []string{AnyRole}
	if !c.RoleAllowed("3") || !c.RoleAllowed("") {
		t.Fatal("* — любая роль")
	}
}
