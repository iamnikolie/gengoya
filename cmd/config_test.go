package cmd

import (
	"bufio"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// Under go test stdin is not a terminal, so readSecret takes the piped path.
func TestReadSecretPipedInput(t *testing.T) {
	r := bufio.NewReader(strings.NewReader("  sk-piped-key \nAIza-second\n"))
	assert.Equal(t, "sk-piped-key", readSecret(r, ""))
	assert.Equal(t, "AIza-second", readSecret(r, ""))
	assert.Equal(t, "", readSecret(r, ""))
}
