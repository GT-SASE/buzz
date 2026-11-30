package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"math/big"
	"reflect"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/safetext"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/lib"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
)

// /config is a private panel for the admin tier: managed forums, the reminders
// switch, and the last changes. The router's gate checks each click from its own
// signed payload, so a copied panel or a role removed since it opened gets nowhere.
//
// The panel's version is carried in each custom_id, and every write sends it to
// ApplyConfigChange, which refuses a stale one. The panel then redraws from the
// database and says that nothing was saved. Guild and actor come only from the signed
// payload, and a channel ID from a click only ever names a channel to look up.
//
// Channels appear as mentions, which Discord renders itself, so a deleted one shows as
// unknown and breaks nothing. The select sends no default values, because a default
// naming a deleted channel is the one thing that could stop the panel being drawn.
//
// ports: sites/discord-bot/src/handlers/config.ts.

const (
	// maxChannelsPerChange: the panel only ever changes one forum at a time, but an
	// audit row can name up to 25.
	maxChannelsPerChange = 3
	// maxPostsRefreshed: re-adding a forum redraws its posts before the panel answers.
	// Each post can take a few Discord calls, so this stops in good time for the panel
	// inside the function's time limit.
	maxPostsRefreshed = 10
	postRefreshBudget = 20 * time.Second
	// slotStartHourUTC is when the day's reminder run starts: the first
	// discord-reminders cron. The reminders port pins it to vercel.toml.
	slotStartHourUTC = 15
)

// forumsShown is how many forums to list, most first: the most that leaves room for the
// roles and changes.
var forumsShown = []int{15, 10, 5, 0}

// requiredPermissions is what the bot needs in a forum, each with the name Discord's
// settings show.
var requiredPermissions = []struct {
	bit  uint
	name safetext.SafeText
}{
	{discord.BitViewChannel, lit("View Channel")},
	{discord.BitSendMessages, lit("Send Messages")},
	{discord.BitSendMessagesInThreads, lit("Send Messages in Threads")},
}

var (
	savedBySomeoneElse = lit("Someone else changed the settings first, so nothing was saved. This panel now shows the latest values. Please try again if you still want the change.")
	notAForum          = lit("That is not a forum in this server, so nothing was changed.")
	cannotCheck        = lit("Discord would not confirm that forum or what the bot can do in it, so nothing was changed. Please try again in a moment.")
	noLongerPossible   = lit("That change is no longer possible, so nothing was saved.")
)

// guildView is what Discord says now. Each part is unknown if it could not be read.
type guildView struct {
	channels   []discord.GuildChannel
	channelsOK bool
	roles      []discord.GuildRole
	rolesOK    bool
}

func (v guildView) channel(id string) (discord.GuildChannel, bool) {
	i := slices.IndexFunc(v.channels, func(c discord.GuildChannel) bool { return c.ID == id })
	if i < 0 {
		return discord.GuildChannel{}, false
	}
	return v.channels[i], true
}

func readGuildView(ctx context.Context, fc *FinishContext) guildView {
	guildID := fc.Actor.GuildID
	var view guildView
	var wg sync.WaitGroup
	wg.Go(func() {
		channels, err := fc.Discord.GetGuildChannels(ctx, guildID)
		view.channels, view.channelsOK = channels, err == nil
	})
	wg.Go(func() {
		roles, err := fc.Discord.GetGuildRoles(ctx, guildID)
		view.roles, view.rolesOK = roles, err == nil
	})
	wg.Wait()
	return view
}

func forumLine(r *renderer, forum bot.ManagedChannel, guildID string, view guildView) safetext.SafeText {
	mention := r.channelMention(forum.ChannelID)
	deleted := join(lit("- "), mention, lit(": deleted from Discord, so you can remove it here"))
	channel, listed := view.channel(forum.ChannelID)
	// The status is only ever set when Discord answers Unknown Channel, and a permission
	// failure never sets it. So it means deleted, unless the channel list now says otherwise.
	if forum.Status == bot.DiscordBotManagedChannelStatusUnavailable {
		if !listed {
			return deleted
		}
		return join(lit("- "), mention, lit(": marked deleted, but Discord lists it. Add it again to resume"))
	}
	if !view.channelsOK {
		return join(lit("- "), mention)
	}
	if !listed {
		return deleted
	}
	if view.rolesOK {
		if canView, known := discord.EveryoneCanView(guildID, view.roles, channel); known && canView {
			return join(lit("- "), mention, lit(": \\@everyone can view this forum"))
		}
	}
	return join(lit("- "), mention)
}

func forumOptionLabel(forum bot.ManagedChannel, view guildView) (safetext.PlainText, error) {
	fallback := "Forum " + forum.ChannelID
	name := fallback
	if channel, listed := view.channel(forum.ChannelID); listed {
		name = channel.Name
	}
	label, err := safetext.PlainLabel(name, 0)
	if err != nil {
		var unusable *safetext.Error
		if !errors.As(err, &unusable) {
			return safetext.PlainText{}, err
		}
		return safetext.PlainLabel(fallback, 0)
	}
	return label, nil
}

// channelIDs are the channel IDs under a key of an audit row's values, and false if it
// has no such list.
func channelIDs(values any, key string) ([]string, bool) {
	list, ok := lib.Field(values, key).([]any)
	if !ok {
		return nil, false
	}
	ids := []string{}
	for _, item := range list {
		if id, isString := item.(string); isString && lib.IsSnowflake(id) {
			ids = append(ids, id)
		}
	}
	return ids, true
}

func changedForums(r *renderer, ids []string) (safetext.SafeText, bool) {
	shown := make([]safetext.SafeText, 0, maxChannelsPerChange)
	for _, id := range ids[:min(len(ids), maxChannelsPerChange)] {
		shown = append(shown, r.channelMention(id))
	}
	list, ok := commaList(shown)
	if more := len(ids) - maxChannelsPerChange; more > 0 && ok {
		return join(list, lit(" and "), r.escape(strconv.Itoa(more)), lit(" more")), true
	}
	return list, ok
}

// sameField says whether a key reads the same in two rows, an absent key being
// unlike a null one, as JSON's undefined is.
func sameField(a, b any, key string) bool {
	av, aOK := lib.FieldOK(a, key)
	bv, bOK := lib.FieldOK(b, key)
	return aOK == bOK && reflect.DeepEqual(av, bv)
}

// adminIsEboard says whether a row's admin role is its E-board role, so E-board's label
// covers it.
func adminIsEboard(values any) bool {
	admin, adminOK := lib.FieldOK(values, "admin_role_id")
	eboard, eboardOK := lib.FieldOK(values, eboardRole.Column)
	return adminOK == eboardOK && reflect.DeepEqual(admin, eboard)
}

func decodeValues(raw []byte) any {
	var values any
	if json.Unmarshal(raw, &values) != nil {
		return nil
	}
	return values
}

// rolesSummary names the roles a binding changed, by label only, so a line stays
// short. A row from before a role existed has no value for it, which counts as
// unchanged. Admin is named only where it was or became a role apart from E-board.
func rolesSummary(change bot.ConfigAudit) safetext.SafeText {
	oldValues, newValues := decodeValues(change.OldValues), decodeValues(change.NewValues)
	if _, isObject := oldValues.(map[string]any); !isObject {
		return lit("chose the roles")
	}
	differs := func(column string) bool {
		_, present := lib.FieldOK(newValues, column)
		return present && !sameField(newValues, oldValues, column)
	}
	adminApart := !adminIsEboard(oldValues) || !adminIsEboard(newValues)
	var changed []safetext.SafeText
	if adminApart && differs("admin_role_id") {
		changed = append(changed, adminLabel)
	}
	for _, club := range clubRoles {
		if differs(club.Column) {
			changed = append(changed, club.Label)
		}
	}
	list, ok := commaList(changed)
	switch {
	case !ok:
		return lit("saved the roles unchanged")
	case len(changed) == 1:
		return join(lit("changed the "), list, lit(" role"))
	}
	return join(lit("changed the roles: "), list)
}

// changeSummary describes one audit row. Only IDs and fixed words reach the message.
func changeSummary(r *renderer, change bot.ConfigAudit) safetext.SafeText {
	if change.Action == "role_bindings" {
		return rolesSummary(change)
	}
	oldValues, newValues := decodeValues(change.OldValues), decodeValues(change.NewValues)
	// A row saved before the explicit lists existed only has the active forums to compare.
	// Those miss a forum that was already unavailable, which is why the lists were added.
	before, _ := channelIDs(oldValues, "active_channel_ids")
	after, _ := channelIDs(newValues, "active_channel_ids")
	added, ok := channelIDs(newValues, "added_channel_ids")
	if !ok {
		added = slices.DeleteFunc(slices.Clone(after), func(id string) bool { return slices.Contains(before, id) })
	}
	removed, ok := channelIDs(newValues, "removed_channel_ids")
	if !ok {
		removed = slices.DeleteFunc(slices.Clone(before), func(id string) bool { return slices.Contains(after, id) })
	}
	var parts []safetext.SafeText
	if forums, present := changedForums(r, added); present {
		parts = append(parts, join(lit("added "), forums))
	}
	if forums, present := changedForums(r, removed); present {
		parts = append(parts, join(lit("removed "), forums))
	}
	if !sameField(newValues, oldValues, "reminders_enabled") {
		if lib.Field(newValues, "reminders_enabled") == true {
			parts = append(parts, lit("turned reminders on"))
		} else {
			parts = append(parts, lit("turned reminders off"))
		}
	}
	if summary, present := commaList(parts); present {
		return summary
	}
	return lit("changed settings")
}

// changeLine is one audit row. Its day is the UTC day of the timestamp.
func changeLine(r *renderer, change bot.ConfigAudit) safetext.SafeText {
	day := r.escape(change.CreatedAt.UTC().Format(time.DateOnly))
	return join(lit("- "), day, lit(", "), r.userMention(change.ActorID), lit(": "), changeSummary(r, change))
}

// roleLines: mentions only render the role's name, because the panel's allowed
// mentions ping nobody. /setup saves E-board as the admin role too, so E-board is shown
// as the admin. An older row can hold a different admin role, which is then shown on
// its own line.
func roleLines(r *renderer, config *bot.GuildConfig) safetext.SafeText {
	adminApart := config.EboardRoleID == nil || *config.EboardRoleID != config.AdminRoleID
	var items []safetext.SafeText
	if adminApart {
		if isChosen(config.AdminRoleID) {
			items = append(items, join(adminLabel, lit(": "), r.roleMention(config.AdminRoleID)))
		} else {
			items = append(items, join(adminLabel, lit(": "), chooseRoleText(eboardRole)))
		}
	}
	for _, club := range clubRoles {
		label := club.Label
		if club == eboardRole && !adminApart {
			label = eboardAdminLabel
		}
		if id := roleOf(config, club); isChosen(id) {
			items = append(items, join(label, lit(": "), r.roleMention(id)))
		} else {
			items = append(items, join(label, lit(": "), chooseRoleText(club)))
		}
	}
	return linesOr(items, lit(""))
}

// dayRunTime is the time of the day's reminder run, which each reader sees in their own
// zone.
func dayRunTime(r *renderer, now time.Time) safetext.SafeText {
	now = now.UTC()
	start := time.Date(now.Year(), now.Month(), now.Day(), slotStartHourUTC, 0, 0, 0, time.UTC)
	return r.timestamp(start.UnixMilli(), safetext.StyleShortTime)
}

// configRoutes are the panel's routes, which draw each other's custom_ids.
type configRoutes struct {
	refresh, remindersOn, remindersOff, addForum, removeForum, confirmRemoval *Route
}

func configHandler() Handler {
	c := &configRoutes{}
	c.refresh = ComponentRoute(CustomIDInput{
		Prefix: "config.view",
		Gate:   NoRow(lib.ActionConfigView),
		Finish: func(ctx context.Context, fc *FinishContext, _ Values) (discord.MessageInput, error) {
			return c.renderPanel(ctx, fc, nil)
		},
	})
	c.remindersOn = ComponentRoute(CustomIDInput{
		Prefix: "config.reminders-on", Fields: []FieldKind{FieldVersion},
		Gate: NoRow(lib.ActionConfigChange), ChangesState: true,
		Finish: func(ctx context.Context, fc *FinishContext, values Values) (discord.MessageInput, error) {
			on := true
			return c.applyChange(ctx, fc, values.Version(0), configChange{reminders: &on}, func(r *renderer) safetext.SafeText {
				return join(lit("Reminders are on. If the day's run (around "), dayRunTime(r, fc.Now()), lit(") has already happened, they resume with the next day's run."))
			})
		},
	})
	c.remindersOff = ComponentRoute(CustomIDInput{
		Prefix: "config.reminders-off", Fields: []FieldKind{FieldVersion},
		Gate: NoRow(lib.ActionConfigChange), ChangesState: true,
		Finish: func(ctx context.Context, fc *FinishContext, values Values) (discord.MessageInput, error) {
			off := false
			return c.applyChange(ctx, fc, values.Version(0), configChange{reminders: &off}, func(*renderer) safetext.SafeText {
				return lit("Reminders are off, so none will be sent.")
			})
		},
	})
	c.addForum = ComponentRoute(CustomIDInput{
		Prefix: "config.add", Fields: []FieldKind{FieldVersion},
		Gate: NoRow(lib.ActionConfigChange), ChangesState: true,
		Finish: func(ctx context.Context, fc *FinishContext, values Values) (discord.MessageInput, error) {
			return c.add(ctx, fc, values.Version(0))
		},
	})
	c.confirmRemoval = ComponentRoute(CustomIDInput{
		Prefix: "config.remove-yes", Fields: []FieldKind{FieldVersion, FieldSnowflake},
		Gate: NoRow(lib.ActionConfigChange), ChangesState: true,
		Finish: func(ctx context.Context, fc *FinishContext, values Values) (discord.MessageInput, error) {
			channelID := values.String(1)
			return c.applyChange(ctx, fc, values.Version(0), configChange{remove: []string{channelID}}, func(r *renderer) safetext.SafeText {
				return join(lit("Removed "), r.channelMention(channelID), lit(". Its events and tasks are kept, and adding it again resumes posting."))
			})
		},
	})
	// c.removeForum shows the warning. Nothing changes until the second click.
	c.removeForum = ComponentRoute(CustomIDInput{
		Prefix: "config.remove", Fields: []FieldKind{FieldVersion},
		Gate: NoRow(lib.ActionConfigChange),
		Finish: func(ctx context.Context, fc *FinishContext, values Values) (discord.MessageInput, error) {
			return c.warnBeforeRemoval(ctx, fc, values.Version(0))
		},
	})
	return Handler{
		Commands: []CommandDefinition{{Name: "config", Description: "Show and change this bot's settings"}},
		Routes: []*Route{
			CommandRoute(CommandInput{
				Path: "config",
				Gate: NoRow(lib.ActionConfigView),
				Finish: func(ctx context.Context, fc *FinishContext, _ Values) (discord.MessageInput, error) {
					return c.renderPanel(ctx, fc, nil)
				},
			}),
			c.refresh, c.remindersOn, c.remindersOff, c.addForum, c.removeForum, c.confirmRemoval,
		},
	}
}

func (c *configRoutes) panelRows(config *bot.GuildConfig, forums []bot.ManagedChannel, view guildView) ([]discord.Row, error) {
	version := config.Version
	var firstErr error
	id := func(route *Route, values ...any) string {
		text, err := route.ID(values...)
		if err != nil && firstErr == nil {
			firstErr = err
		}
		return text
	}
	var rows []discord.Row
	row := func(items ...discord.Item) {
		built, err := discord.ActionRow(items...)
		if err != nil && firstErr == nil {
			firstErr = err
		}
		rows = append(rows, built)
	}
	button := func(customID string, label safetext.PlainText, style discord.ButtonStyle) discord.Item {
		built, err := discord.NewButton(discord.ButtonInput{CustomID: customID, Label: label, Style: style})
		if err != nil && firstErr == nil {
			firstErr = err
		}
		return built
	}

	addHint := safetext.PlainLit("Add a managed forum")
	addSelect, err := discord.NewChannelSelect(discord.ChannelSelectInput{
		CustomID: id(c.addForum, version), ChannelTypes: []int{discord.ChannelGuildForum}, Placeholder: &addHint,
	})
	if err != nil {
		return nil, err
	}
	row(addSelect)
	if config.RemindersEnabled {
		row(button(id(c.remindersOff, version), safetext.PlainLit("Turn reminders off"), discord.ButtonDanger),
			button(id(c.refresh), safetext.PlainLit("Refresh"), discord.ButtonSecondary))
	} else {
		row(button(id(c.remindersOn, version), safetext.PlainLit("Turn reminders on"), discord.ButtonSuccess),
			button(id(c.refresh), safetext.PlainLit("Refresh"), discord.ButtonSecondary))
	}
	if len(forums) > 0 {
		options := make([]discord.SelectOption, 0, safetext.LimitSelectOptions)
		for _, forum := range forums[:min(len(forums), safetext.LimitSelectOptions)] {
			label, err := forumOptionLabel(forum, view)
			if err != nil {
				return nil, err
			}
			options = append(options, discord.SelectOption{Label: label, Value: forum.ChannelID})
		}
		removeHint := safetext.PlainLit("Remove a managed forum")
		removeSelect, err := discord.NewStringSelect(discord.StringSelectInput{
			CustomID: id(c.removeForum, version), Placeholder: &removeHint, Options: options,
		})
		if err != nil {
			return nil, err
		}
		row(removeSelect)
	}
	return rows, firstErr
}

func (c *configRoutes) renderPanel(ctx context.Context, fc *FinishContext, note *safetext.SafeText) (discord.MessageInput, error) {
	guildID := fc.Actor.GuildID
	var (
		config  *bot.GuildConfig
		forums  bot.Capped[bot.ManagedChannel]
		changes bot.Capped[bot.ConfigAudit]
		view    guildView
		errs    [3]error
		wg      sync.WaitGroup
	)
	wg.Go(func() { config, errs[0] = fc.DB.GetGuildConfig(ctx, guildID) })
	wg.Go(func() { forums, errs[1] = fc.DB.ListManagedChannels(ctx, guildID) })
	wg.Go(func() { changes, errs[2] = fc.DB.ListRecentConfigChanges(ctx, guildID) })
	wg.Go(func() { view = readGuildView(ctx, fc) })
	wg.Wait()
	if err := errors.Join(errs[:]...); err != nil {
		return discord.MessageInput{}, err
	}
	if config == nil {
		return discord.MessageInput{}, handlerFailure("config row gone")
	}
	shown := slices.DeleteFunc(slices.Clone(forums.Rows), func(forum bot.ManagedChannel) bool {
		return forum.Status == bot.DiscordBotManagedChannelStatusRemoved
	})

	var r renderer
	forumSection := func(limit int) safetext.SafeText {
		items := make([]safetext.SafeText, 0, limit)
		for _, forum := range shown[:min(len(shown), limit)] {
			items = append(items, forumLine(&r, forum, guildID, view))
		}
		section := linesOr(items, lit("None yet. The bot posts only in managed forums."))
		if more := len(shown) - limit; more > 0 {
			return join(section, lit("\nAnd "), r.escape(strconv.Itoa(more)), lit(" more."))
		}
		return section
	}
	changeItems := make([]safetext.SafeText, len(changes.Rows))
	for i, change := range changes.Rows {
		changeItems[i] = changeLine(&r, change)
	}
	changeLines := linesOr(changeItems, lit("None yet."))
	reminders, whenOff := lit("on"), lit("")
	if !config.RemindersEnabled {
		reminders = lit("off")
		// The run closes the day's slot even with nothing to send, and the slot stays closed.
		whenOff = join(lit("\nTurning them on after the day's run (around "), dayRunTime(&r, fc.Now()),
			lit(") does not reopen it: they resume with the next day's run."))
	}
	channelsNote := lit("")
	if !view.channelsOK {
		channelsNote = lit("\nCould not read this server's channels, so deleted and visible forums are not flagged.")
	}
	roles := roleLines(&r, config)
	compose := func(limit int) safetext.SafeText {
		body := join(lit("**Bot settings**\nReminders: **"), reminders, lit("**"), whenOff,
			lit("\n\n**Roles**\n"), roles,
			lit("\n\n**Managed forums**\n"), forumSection(limit), channelsNote,
			lit("\n\n**Last changes**\n"), changeLines)
		if note == nil {
			return body
		}
		return join(*note, lit("\n\n"), body)
	}
	// Roles and the last changes can leave less room, so fewer forums are listed then.
	// The removal select below still offers them.
	content := compose(0)
	for _, limit := range forumsShown {
		if text := compose(limit); safetext.IsWithinLimit(text.String(), safetext.LimitContent) {
			content = text
			break
		}
	}
	if r.err != nil {
		return discord.MessageInput{}, r.err
	}
	rows, err := c.panelRows(config, shown, view)
	if err != nil {
		return discord.MessageInput{}, err
	}
	// The panel names members only as text. Nobody is pinged.
	return discord.MessageInput{Content: content, Components: rows}, nil
}

type configChange struct {
	reminders *bool
	add       []string
	remove    []string
}

// applyChange makes a change as the actor, with the version the panel carried. A stale
// version, or a change that is no longer possible, redraws the panel and says nothing
// was saved. saved says what was done, and may do more, once the change is in.
func (c *configRoutes) applyChange(ctx context.Context, fc *FinishContext, version int32, change configChange, saved func(*renderer) safetext.SafeText) (discord.MessageInput, error) {
	// Literal arguments: guild and actor from the signed payload, the rest named here.
	_, err := fc.DB.ApplyConfigChange(ctx, bot.ConfigChangeInput{
		GuildID: fc.Actor.GuildID, ActorID: fc.Actor.UserID, ExpectedVersion: version,
		RemindersEnabled: change.reminders, AddChannelIDs: change.add, RemoveChannelIDs: change.remove,
	})
	if dbErr := (*bot.Error)(nil); errors.As(err, &dbErr) {
		switch dbErr.Category {
		case bot.StaleVersion:
			return c.renderPanel(ctx, fc, &savedBySomeoneElse)
		case bot.Constraint:
			return c.renderPanel(ctx, fc, &noLongerPossible)
		}
	}
	if err != nil {
		return discord.MessageInput{}, err
	}
	var r renderer
	note := saved(&r)
	if r.err != nil {
		return discord.MessageInput{}, r.err
	}
	return c.renderPanel(ctx, fc, &note)
}

// refreshForumPosts: what changed while a forum was removed never reached its posts,
// and a closed event has no later change to bring its post up to date. So re-adding
// redraws the most recently changed posts, sends the hand-offs their active events are
// owed, and says how far it got. The forum is already added and stays added.
func (c *configRoutes) refreshForumPosts(ctx context.Context, fc *FinishContext, channelID string) (safetext.SafeText, error) {
	events, err := fc.DB.ListRecentEventsInChannel(ctx, fc.Actor.GuildID, channelID, maxPostsRefreshed)
	if err != nil {
		logFailure(fc.Log, lib.ActionConfigChange, err)
		return lit(" Its event posts could not be checked, so some may be out of date."), nil
	}
	deadline := fc.Now().Add(postRefreshBudget)
	updated := 0
	for _, event := range events.Rows {
		if !fc.Now().Before(deadline) {
			break
		}
		if fc.Posts.RefreshOverview(ctx, fc, event) {
			updated++
		}
		// A step finished while the forum was removed told nobody, and is owed it now.
		if event.Status == bot.DiscordBotEventStatusActive {
			fc.Posts.RetryHandoffs(ctx, fc, event)
		}
	}
	var r renderer
	missed := len(events.Rows) - updated
	if missed == 0 && !events.Truncated {
		if updated == 0 {
			return lit(""), nil
		}
		return join(lit(" Its "), r.escape(strconv.Itoa(updated)), lit(" event post(s) are up to date.")), r.err
	}
	text := join(lit(" Updated "), r.escape(strconv.Itoa(updated)), lit(" of its event posts."))
	if missed > 0 {
		text = join(text, lit(" "), r.escape(strconv.Itoa(missed)), lit(" could not be updated."))
	}
	if events.Truncated {
		text = join(text, lit(" Older posts were not checked."))
	}
	return text, r.err
}

func missingPermissions(permissions *big.Int) (safetext.SafeText, bool) {
	var missing []safetext.SafeText
	for _, required := range requiredPermissions {
		if !lib.HasPermission(permissions, lib.Perm(required.bit)) {
			missing = append(missing, required.name)
		}
	}
	return commaList(missing)
}

// botPermissionsIn is what the bot can do in a chosen forum: what Discord reports for
// that channel, or else what its roles and the forum's overwrites add up to. Nil if
// neither is available. The top-level app_permissions is not used, because it
// describes the channel the panel was opened in.
func botPermissionsIn(ctx context.Context, fc *FinishContext, fromResolved *big.Int, forum discord.GuildChannel, forumKnown bool, view guildView) *big.Int {
	if fromResolved != nil {
		return fromResolved
	}
	if !forumKnown || !view.rolesOK {
		return nil
	}
	appID := fc.Payload.ApplicationID
	memberRoleIDs, err := fc.Discord.GetGuildMemberRoleIDs(ctx, fc.Actor.GuildID, appID)
	if err != nil {
		return nil
	}
	return discord.ChannelPermissions(discord.ChannelAccessInput{
		GuildID: fc.Actor.GuildID, Roles: view.roles, Channel: forum, MemberRoleIDs: memberRoleIDs, MemberID: appID,
	})
}

// onlySelected is the one value of a select of this type. Each select here takes
// exactly one.
func onlySelected(fc *FinishContext, componentType int) (string, bool) {
	raw := fc.Payload.Raw()
	values, ok := discord.SelectedValues(raw)
	if !ok || !discord.IsComponentType(raw, componentType) || len(values) != 1 {
		return "", false
	}
	return values[0], true
}

func (c *configRoutes) add(ctx context.Context, fc *FinishContext, version int32) (discord.MessageInput, error) {
	guildID := fc.Actor.GuildID
	panel := func(note safetext.SafeText) (discord.MessageInput, error) { return c.renderPanel(ctx, fc, &note) }

	channelID, ok := onlySelected(fc, discord.ComponentChannelSelect)
	if !ok {
		return panel(notAForum)
	}
	resolved, ok := discord.ResolvedChannelOf(fc.Payload.Raw(), channelID)
	if !ok || resolved.Type != discord.ChannelGuildForum || (resolved.GuildID != "" && resolved.GuildID != guildID) {
		return panel(notAForum)
	}

	managed, err := fc.DB.ListManagedChannels(ctx, guildID)
	if err != nil {
		return discord.MessageInput{}, err
	}
	var known *bot.ManagedChannel
	if i := slices.IndexFunc(managed.Rows, func(row bot.ManagedChannel) bool { return row.ChannelID == channelID }); i >= 0 {
		known = &managed.Rows[i]
	}
	if known != nil && known.Status == bot.DiscordBotManagedChannelStatusActive {
		mention, err := safetext.ChannelMention(channelID)
		if err != nil {
			return discord.MessageInput{}, err
		}
		return panel(join(mention, lit(" is already managed, so nothing was changed.")))
	}

	view := readGuildView(ctx, fc)
	forum, listed := view.channel(channelID)
	if view.channelsOK && (!listed || forum.Type != discord.ChannelGuildForum) {
		return panel(notAForum)
	}
	// Discord may leave the guild out of `resolved`, so this needs one or the other.
	if !view.channelsOK && resolved.GuildID == "" {
		return panel(cannotCheck)
	}

	permissions := botPermissionsIn(ctx, fc, resolved.AppPermissions, forum, listed, view)
	if permissions == nil {
		return panel(cannotCheck)
	}
	if missing, present := missingPermissions(permissions); present {
		return panel(join(lit("The bot is missing these permissions in that forum: "), missing,
			lit(". Grant them, then add it again. Nothing was changed.")))
	}
	return c.applyChange(ctx, fc, version, configChange{add: []string{channelID}}, func(r *renderer) safetext.SafeText {
		added := join(lit("Added "), r.channelMention(channelID), lit("."))
		// A forum with no row yet can have no events.
		if known == nil {
			return added
		}
		refreshed, err := c.refreshForumPosts(ctx, fc, channelID)
		r.note(refreshed, err)
		return join(added, refreshed)
	})
}

func (c *configRoutes) warnBeforeRemoval(ctx context.Context, fc *FinishContext, version int32) (discord.MessageInput, error) {
	guildID := fc.Actor.GuildID
	panel := func(note safetext.SafeText) (discord.MessageInput, error) { return c.renderPanel(ctx, fc, &note) }
	if configVersion(fc.Config) != version {
		return panel(savedBySomeoneElse)
	}
	channelID, ok := onlySelected(fc, discord.ComponentStringSelect)
	if !ok || !lib.IsSnowflake(channelID) {
		return panel(notAForum)
	}
	forums, err := fc.DB.ListManagedChannels(ctx, guildID)
	if err != nil {
		return discord.MessageInput{}, err
	}
	isManaged := slices.ContainsFunc(forums.Rows, func(forum bot.ManagedChannel) bool {
		return forum.ChannelID == channelID && forum.Status != bot.DiscordBotManagedChannelStatusRemoved
	})
	if !isManaged {
		return panel(lit("That forum is not managed, so nothing was changed."))
	}

	count, err := fc.DB.CountOpenTasksInChannel(ctx, guildID, channelID)
	if err != nil {
		return discord.MessageInput{}, err
	}
	var r renderer
	over := lit("")
	if count.Truncated {
		over = lit("over ")
	}
	confirmID, idErr := c.confirmRemoval.ID(version, channelID)
	keepID, keepErr := c.refresh.ID()
	if err := errors.Join(idErr, keepErr, r.err); err != nil {
		return discord.MessageInput{}, err
	}
	remove, err := discord.NewButton(discord.ButtonInput{CustomID: confirmID, Label: safetext.PlainLit("Remove it"), Style: discord.ButtonDanger})
	if err != nil {
		return discord.MessageInput{}, err
	}
	keep, err := discord.NewButton(discord.ButtonInput{CustomID: keepID, Label: safetext.PlainLit("Keep it")})
	if err != nil {
		return discord.MessageInput{}, err
	}
	row, err := discord.ActionRow(remove, keep)
	if err != nil {
		return discord.MessageInput{}, err
	}
	return discord.MessageInput{
		Content: join(lit("**Remove "), r.channelMention(channelID), lit("?**\nIt has "), over, r.escape(strconv.Itoa(count.Count)),
			lit(" open task(s). The bot will stop posting there, including reminders. The tasks are kept, /mytasks still lists them, and adding the forum again resumes posting.")),
		Components: []discord.Row{row},
	}, r.err
}
