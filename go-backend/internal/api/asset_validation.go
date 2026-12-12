package api

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"

	"golang.org/x/image/font/sfnt"
	_ "golang.org/x/image/webp"
)

var secretSettingKeys = []string{"bot_token", "cf_turnstile_secret", "recaptcha_secret", "hcaptcha_secret", "telegram_proxy_url", "local_bot_api_hash"}

func validateAppearanceAsset(kind, extension string, content []byte) error {
	if kind == "logo" {
		cfg, format, err := image.DecodeConfig(bytes.NewReader(content))
		formats := map[string]string{".png": "png", ".jpg": "jpeg", ".jpeg": "jpeg", ".gif": "gif", ".webp": "webp"}
		if err != nil || formats[extension] != format || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 8192 || cfg.Height > 8192 {
			return fmt.Errorf("invalid image content or dimensions")
		}
		return nil
	}
	switch extension {
	case ".ttf", ".otf":
		if _, err := sfnt.Parse(content); err != nil {
			return fmt.Errorf("invalid font content")
		}
	case ".woff", ".woff2":
		minimum := 44
		magic := "wOFF"
		if extension == ".woff2" {
			minimum = 48
			magic = "wOF2"
		}
		if len(content) < minimum || string(content[:4]) != magic || binary.BigEndian.Uint32(content[8:12]) != uint32(len(content)) || binary.BigEndian.Uint16(content[12:14]) == 0 || binary.BigEndian.Uint16(content[14:16]) != 0 || binary.BigEndian.Uint32(content[16:20]) > 40<<20 {
			return fmt.Errorf("invalid font container")
		}
	default:
		return fmt.Errorf("unsupported font format")
	}
	return nil
}
