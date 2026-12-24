package domain

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNewCustomer(t *testing.T) {
	assert.Nil(t, NewCustomer(" ", "***.982.247-**", "a@example.com", ""), "a masked document identifies nobody")
	assert.Equal(t, &Customer{Name: "Rita", Phone: "11 9"}, NewCustomer("Rita", "123", "", " 11  9"))
	assert.Equal(t, "12ABC34501DE35", NewCustomer("", "12.abc.345/01DE-35", "", "").Document)
}
