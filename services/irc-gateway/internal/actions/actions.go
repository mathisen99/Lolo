package actions

import (
	"errors"

	"lolo.local/irc-gateway/internal/addressing"
	"lolo.local/irc-gateway/internal/state"
)

type Access struct {
	DB      *state.Store
	Actor   state.Actor
	Mapping string
}

func (a Access) Channel(ch string, join bool) error {
	if !addressing.Channel(ch) {
		return errors.New("invalid channel")
	}
	role, err := a.DB.Role(a.Actor.Mask)
	if err != nil {
		return err
	}
	if role != "admin" && role != "owner" {
		return state.ErrDenied
	}
	return a.DB.SetChannel(addressing.Fold(ch, a.Mapping), ch, join)
}
