// Package discord holds what the bot knows about Discord's wire formats: the
// payload constants, signature checks, strict payload parsing and the builders
// of every body the bot sends. Text reaches a message only through package
// safetext, and requests only leave through package client.
package discord

// The wire values below are Discord's, as in discord-api-types v10. Only those
// the bot uses are listed.

// Interaction types.
const (
	InteractionPing                           = 1
	InteractionApplicationCommand             = 2
	InteractionMessageComponent               = 3
	InteractionApplicationCommandAutocomplete = 4
	InteractionModalSubmit                    = 5
)

// Interaction response types.
const (
	ResponsePong                                 = 1
	ResponseChannelMessageWithSource             = 4
	ResponseDeferredChannelMessageWithSource     = 5
	ResponseDeferredMessageUpdate                = 6
	ResponseUpdateMessage                        = 7
	ResponseApplicationCommandAutocompleteResult = 8
	ResponseModal                                = 9
)

// Application command types.
const CommandTypeChatInput = 1

// Application command option types.
const (
	OptionSubcommand      = 1
	OptionSubcommandGroup = 2
	OptionString          = 3
	OptionUser            = 6
	OptionChannel         = 7
	OptionRole            = 8
)

// Interaction contexts and the integration an application is installed by.
const (
	ContextGuild = 0
	ContextBotDM = 1

	IntegrationGuildInstall = 0
)

// Message flags.
const (
	MessageFlagSuppressEmbeds = 1 << 2
	MessageFlagEphemeral      = 1 << 6
)

// Component types.
const (
	ComponentActionRow     = 1
	ComponentButton        = 2
	ComponentStringSelect  = 3
	ComponentTextInput     = 4
	ComponentRoleSelect    = 6
	ComponentChannelSelect = 8
)

// Channel types.
const (
	ChannelGuildText          = 0
	ChannelAnnouncementThread = 10
	ChannelPublicThread       = 11
	ChannelPrivateThread      = 12
	ChannelGuildForum         = 15
	ChannelGuildMedia         = 16
)

// Permission bits, as positions for lib.Perm.
const (
	BitAdministrator         uint = 3
	BitViewChannel           uint = 10
	BitSendMessages          uint = 11
	BitManageRoles           uint = 28
	BitSendMessagesInThreads uint = 38
)

// Permission overwrite types.
const (
	OverwriteForRole   = 0
	OverwriteForMember = 1
)

// IsThreadChannelType says whether a channel type is a thread. A thread's
// parent_id is its channel. Elsewhere it is only a category.
func IsThreadChannelType(channelType int) bool {
	switch channelType {
	case ChannelAnnouncementThread, ChannelPublicThread, ChannelPrivateThread:
		return true
	}
	return false
}

// IsForumChannelType says whether a channel type holds forum posts.
func IsForumChannelType(channelType int) bool {
	return channelType == ChannelGuildForum || channelType == ChannelGuildMedia
}
