// Package aireuse decides which messages may reuse an earlier AI verdict and
// identifies their content. Spam is usually posted many times with the same
// text; reusing the verdict saves AI calls and keeps decisions consistent.
package aireuse

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"unicode/utf8"
)

// MinRunes is the shortest normalized text whose verdict is reused. Short
// replies ("好的", "是的") depend on the conversation, so they are always sent
// to the AI with their context.
const MinRunes = 20

// Normalize collapses whitespace and case so trivially different copies of
// the same message share a verdict.
func Normalize(text string) string {
	return strings.ToLower(strings.Join(strings.Fields(text), " "))
}

// Eligible reports whether a message is long enough to reuse a verdict.
func Eligible(text string) bool {
	return utf8.RuneCountInString(Normalize(text)) >= MinRunes
}

// ContentHash identifies the normalized text without storing it.
func ContentHash(text string) string {
	sum := sha256.Sum256([]byte(Normalize(text)))
	return hex.EncodeToString(sum[:])
}
