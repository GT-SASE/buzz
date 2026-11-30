package handlers

import "slices"

// Registry is everything the bot answers: the router the endpoint uses, and the
// commands that registering sends to Discord. To add a handler, add its constructor to
// the list. Nothing else changes.
func Registry() (*Router, []CommandDefinition, error) {
	handlers := []Handler{configHandler(), eventHandler(), mytasksHandler(), pingHandler(), setupHandler(), taskHandler()}
	router, err := NewRouter(handlers...)
	if err != nil {
		return nil, nil, err
	}
	var commands []CommandDefinition
	for _, handler := range handlers {
		commands = append(commands, handler.Commands...)
	}
	return router, commands, nil
}

// pendingCommands are the commands the TypeScript bot answers and this package does
// not yet. Registering replaces a server's whole command list, so `buzzctl discord
// register` refuses to run while any are left, and a test of the registered JSON fails
// when a command moves out of this list without its handler being added to Registry,
// or the other way round. The command that ports /task removes "task" here, and the one
// that ports /event removes "event".
var pendingCommands = []string{"event"}

// PendingCommands lists the commands Registry does not have yet, by name.
func PendingCommands() []string { return slices.Clone(pendingCommands) }
