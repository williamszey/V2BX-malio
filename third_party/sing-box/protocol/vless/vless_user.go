package vless

import (
	"slices"

	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing/common"
)

func (h *Inbound) AddUsers(users []option.VLESSUser) error {
	h.usersMu.Lock()
	defer h.usersMu.Unlock()
	h.users = append(h.users, users...)
	h.updateUsers()
	return nil
}

func (h *Inbound) DelUsers(names []string) error {
	h.usersMu.Lock()
	defer h.usersMu.Unlock()
	removed := make(map[string]struct{}, len(names))
	for _, name := range names {
		removed[name] = struct{}{}
	}
	h.users = slices.DeleteFunc(h.users, func(user option.VLESSUser) bool {
		_, revoke := removed[user.Name]
		return revoke
	})
	h.updateUsers()
	return nil
}

func (h *Inbound) updateUsers() {
	h.service.UpdateUsers(
		h.users,
		common.Map(h.users, func(user option.VLESSUser) string { return user.UUID }),
		common.Map(h.users, func(user option.VLESSUser) string { return user.Flow }),
	)
}
