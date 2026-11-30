package handlers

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
