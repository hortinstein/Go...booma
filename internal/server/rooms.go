package server

import (
	"fmt"
	"math/rand"
	"sort"
	"strconv"
	"strings"

	"bogoma/internal/protocol"
	"bogoma/internal/quest"
	"bogoma/internal/world"
)

// notifyLeave tells the remaining members of a room that someone left
// (69 for lobbies, 66 for games).
func (s *Session) notifyLeave(res world.LeaveResult) { s.srv.notifyLeave(s.player, res) }

// notifyLeave tells the rest of a room that from left it.
func (srv *Server) notifyLeave(from *world.Player, res world.LeaveResult) {
	if res.Room == nil {
		return
	}
	cmd := byte(protocol.CmdLeaveLobby)
	if res.Room.Kind == world.KindGame {
		cmd = protocol.CmdLeaveGame
	}
	payload := protocol.LeaveLobby(byte(res.ClientID), byte(res.Leader))
	for _, m := range res.Remaining {
		m.Relay(from, cmd, byte(res.ClientID), payload)
	}
}

// joinLobby handles 84 (lobby teleporter) and lobby menu selections.
func (s *Session) joinLobby(num int) error {
	block := s.srv.World.PlayerView(s.player).Block
	if block == 0 {
		block = 1
	}
	return s.joinLobbyInBlock(block, num)
}

// joinLobbyInBlock moves the player into a lobby:
//
//	-> 69 to the old room's members (if any)
//	-> 83 lobby list (first time only, so the teleporter menu works)
//	-> 67 to the joiner: all members' lobby data + character blocks
//	-> 68 to every other member: just the joiner
//	-> 01 lobby greeting / B0 ticker
func (s *Session) joinLobbyInBlock(block, num int) error {
	res := s.srv.World.LeaveRoom(s.player)
	s.notifyLeave(res)
	cfg := s.srv.Config.Get()
	if num < 0 || num > cfg.LobbiesPerBlock {
		num = 0
	}
	jr, err := s.srv.World.JoinLobby(s.player, s.ship, block, num)
	if err != nil {
		s.send(protocol.CmdMessageBox, 0, protocol.HeaderText(0, err.Error()))
		return err
	}
	if !s.sentLobbyList {
		flag, payload := protocol.LobbyList(MenuLobby, 15)
		s.send(protocol.CmdLobbyList, flag, payload)
		s.sentLobbyList = true
	}
	lobbyIdx := byte(jr.Room.Number - 1)
	var all []protocol.LobbyPlayer
	for _, m := range jr.Members {
		all = append(all, m.LobbyPlayer())
	}
	flag, payload := protocol.JoinLobby(byte(jr.ClientID), byte(jr.Leader), lobbyIdx, byte(block), 0, all)
	s.send(protocol.CmdJoinLobby, flag, payload)
	me := []protocol.LobbyPlayer{s.player.LobbyPlayer()}
	for _, o := range jr.Others {
		flag, payload := protocol.JoinLobby(byte(o.ClientID), byte(jr.Leader), lobbyIdx, byte(block), 0, me)
		o.Relay(s.player, protocol.CmdAddToLobby, flag, payload)
	}
	s.srv.logf("%s joined %s as client %d (%d players)", s.name(), jr.Room.Label(), jr.ClientID, len(jr.Members))
	if cfg.Welcome.LobbyGreeting != "" {
		s.send(protocol.CmdMessageBox, 0, protocol.HeaderText(0, cfg.Welcome.LobbyGreeting))
	}
	if cfg.Welcome.TickerMessage != "" {
		s.send(protocol.CmdTextMessage, 0, protocol.HeaderText(0, cfg.Welcome.TickerMessage))
	}
	return nil
}

// onChat handles 06. The client sends just its text; the server relays it to
// everyone in the room (including the sender, whose own bubble appears only
// when the echo arrives) as "<name>\t<text>" with the sender's guild card.
func (s *Session) onChat(p protocol.Packet) error {
	_, text := protocol.ParseHeaderText(p.Payload)
	clean := protocol.StripColor(text)
	if s.player.Room() == nil {
		return nil
	}
	if strings.HasPrefix(clean, "$") {
		s.chatCommand(clean)
		return nil // commands are not relayed to the room
	}
	s.srv.World.RecordChat(s.player, sanitize(clean))
	payload := protocol.HeaderText(s.player.GuildCard, s.player.Name()+"\t"+text)
	for _, m := range s.srv.World.RoomMembers(s.player, false) {
		m.Relay(s.player, protocol.CmdChat, 0, payload)
	}
	return nil
}

// onBroadcast relays 60/6C to everyone else in the room after letting the
// world inspect it for telemetry.
func (s *Session) onBroadcast(p protocol.Packet) {
	s.srv.World.ObserveSubcommands(s.player, p.Payload, nil)
	for _, m := range s.srv.World.RoomMembers(s.player, true) {
		m.Relay(s.player, p.Command, p.Flag, p.Payload)
	}
}

// onTarget relays 62/6D to the client ID in header.flag.
func (s *Session) onTarget(p protocol.Packet) {
	target := s.srv.World.MemberByClientID(s.player, int(p.Flag))
	s.srv.World.ObserveSubcommands(s.player, p.Payload, target)
	if target != nil {
		target.Relay(s.player, p.Command, p.Flag, p.Payload)
	}
}

// ---------------------------------------------------------------------------
// Games

func (s *Session) block() int { return s.srv.World.PlayerView(s.player).Block }

func (s *Session) gameInfo(id uint32) string {
	for _, r := range s.srv.World.Games(s.ship, s.block()) {
		if r.ID == id {
			text := fmt.Sprintf("%s\n", r.Name)
			for _, m := range r.Members() {
				v := s.srv.World.PlayerView(m)
				text += fmt.Sprintf("%s Lv%d %s\n", v.Name, v.Level, v.Class)
			}
			return text
		}
	}
	return "This game no longer exists."
}

// sendGameList answers 08 with the games in the player's block.
func (s *Session) sendGameList() {
	var items []protocol.MenuItem
	for _, r := range s.srv.World.Games(s.ship, s.block()) {
		flags := byte(0x40) // v2-only game (name renders in orange)
		if r.Password != "" {
			flags |= 0x02
		}
		items = append(items, protocol.MenuItem{MenuID: MenuGame, ItemID: r.ID, Name: r.Name,
			Difficulty: 0x22 + r.Difficulty, Players: byte(len(r.Members())), Flags: flags})
	}
	flag, payload := protocol.Menu("GAMES", MenuGame, items)
	s.send(protocol.CmdGameList, flag, payload)
}

// onCreateGame handles C1: create a team room and move the creator into it.
func (s *Session) onCreateGame(p protocol.Packet) error {
	g := protocol.ParseCreateGame(p.Payload)
	if g.Name == "" {
		g.Name = s.player.Name() + "'s game"
	}
	res := s.srv.World.LeaveRoom(s.player)
	s.notifyLeave(res)
	jr, err := s.srv.World.CreateGame(s.player, g.Name, g.Password, g.Difficulty, rand.Uint32())
	if err != nil {
		s.send(protocol.CmdMessageBox, 0, protocol.HeaderText(0, err.Error()))
		return s.joinLobby(0)
	}
	s.sendJoinGame(jr)
	s.srv.logf("%s created game %q (difficulty %d)", s.name(), g.Name, g.Difficulty)
	return nil
}

func (s *Session) joinGame(id uint32, password string) error {
	res := s.srv.World.LeaveRoom(s.player)
	jr, err := s.srv.World.JoinGame(s.player, id, password)
	if err != nil {
		s.notifyLeave(res)
		s.send(protocol.CmdMessageBox, 0, protocol.HeaderText(0, err.Error()))
		return s.joinLobby(0)
	}
	s.notifyLeave(res)
	s.sendJoinGame(jr)
	return nil
}

// sendJoinGame sends 64 to the joiner and 65 to existing members. The existing
// leader then streams map/enemy state to the joiner via 62/6D subcommands,
// which we simply forward.
func (s *Session) sendJoinGame(jr world.JoinResult) {
	r := jr.Room
	var slots [4]*protocol.LobbyPlayer
	for _, m := range jr.Members {
		lp := m.LobbyPlayer()
		slots[m.ClientID] = &lp
	}
	flag, payload := protocol.JoinGame(byte(jr.ClientID), byte(jr.Leader), r.Difficulty, r.SectionID, r.Seed, r.Variations, slots)
	s.send(protocol.CmdJoinGame, flag, payload)
	me := []protocol.LobbyPlayer{s.player.LobbyPlayer()}
	for _, o := range jr.Others {
		f, pl := protocol.JoinLobby(byte(o.ClientID), byte(jr.Leader), 0, 0, 0, me)
		o.Relay(s.player, protocol.CmdAddToGame, f, pl)
	}
	s.srv.World.SetStage(s.player, "game", -1, 0)
}

// ---------------------------------------------------------------------------
// Quests (Hunter's Guild counter)

func (s *Session) offeredQuests() map[string][]*quest.Quest {
	cfg := s.srv.Config.Get()
	out := map[string][]*quest.Quest{}
	for _, q := range s.srv.Quests.List() {
		offer, ok := cfg.QuestOffer(q.ID)
		if ok && !offer.Enabled {
			continue
		}
		cat := q.Category
		if ok && offer.Category != "" {
			cat = offer.Category
		}
		if !ok && q.Source != "builtin" && q.Source != "edited" {
			// Imported quests appear once they are enabled on the dashboard.
			continue
		}
		out[cat] = append(out[cat], q)
	}
	return out
}

// sendQuestCategories answers A2 with the list of categories.
func (s *Session) sendQuestCategories() {
	byCat := s.offeredQuests()
	s.categories = s.categories[:0]
	for c := range byCat {
		s.categories = append(s.categories, c)
	}
	sort.Strings(s.categories)
	var entries []protocol.QuestMenuEntry
	for i, c := range s.categories {
		entries = append(entries, protocol.QuestMenuEntry{MenuID: MenuQuestCategory, ItemID: uint32(i), Name: c,
			Short: fmt.Sprintf("%d quest(s)", len(byCat[c]))})
	}
	if len(entries) == 0 {
		s.send(protocol.CmdMessageBox, 0, protocol.HeaderText(0, "No quests are offered right now."))
		return
	}
	flag, payload := protocol.QuestMenu(entries)
	s.send(protocol.CmdQuestMenu, flag, payload)
}

func (s *Session) sendQuestList(cat int) {
	if cat < 0 || cat >= len(s.categories) {
		return
	}
	quests := s.offeredQuests()[s.categories[cat]]
	s.questList = s.questList[:0]
	var entries []protocol.QuestMenuEntry
	for i, q := range quests {
		s.questList = append(s.questList, q.ID)
		entries = append(entries, protocol.QuestMenuEntry{MenuID: MenuQuest, ItemID: uint32(i), Name: q.Name, Short: q.Short})
	}
	flag, payload := protocol.QuestMenu(entries)
	s.send(protocol.CmdQuestMenu, flag, payload)
}

// startQuest sends the selected quest to everyone in the game:
//
//	44 open file (.bin), 44 open file (.dat), then 13 chunks of 0x400 bytes.
//
// DC v1/v2 clients start the quest automatically once both files are complete.
func (s *Session) startQuest(idx int) error {
	if idx < 0 || idx >= len(s.questList) {
		return fmt.Errorf("invalid quest index %d", idx)
	}
	id := s.questList[idx]
	q, ok := s.srv.Quests.Get(id)
	if !ok {
		return fmt.Errorf("quest %s vanished", id)
	}
	files, err := s.srv.Quests.Files(id)
	if err != nil {
		return err
	}
	members := s.srv.World.RoomMembers(s.player, false)
	for _, m := range members {
		SendQuestFiles(m, q, files)
	}
	s.srv.World.SetQuest(s.player, id)
	s.srv.logf("%s started quest %q for %d player(s) (bin %d bytes, dat %d bytes compressed)", s.name(), q.Name, len(members), len(files.Bin), len(files.Dat))
	return nil
}

// SendQuestFiles streams a quest's two files to one client.
func SendQuestFiles(to world.Sender, q *quest.Quest, f quest.Files) {
	bin, dat := padQuestFile(f.Bin), padQuestFile(f.Dat)
	to.Send(protocol.CmdOpenFile, 0, protocol.OpenFile(q.Name, q.BinFilename(), len(bin)))
	to.Send(protocol.CmdOpenFile, 1, protocol.OpenFile(q.Name, q.DatFilename(), len(dat)))
	for _, file := range []struct {
		name string
		data []byte
	}{{q.BinFilename(), bin}, {q.DatFilename(), dat}} {
		for off, chunk := 0, 0; off < len(file.data); off, chunk = off+0x400, chunk+1 {
			end := off + 0x400
			if end > len(file.data) {
				end = len(file.data)
			}
			to.Send(protocol.CmdWriteFile, byte(chunk), protocol.WriteFileChunk(file.name, file.data[off:end]))
		}
	}
}

// padQuestFile works around a client bug: a download is considered complete
// only when a chunk shorter than 0x400 arrives, so a file whose size is an
// exact multiple of 0x400 gets one extra byte (ignored after the PRS stop code).
func padQuestFile(b []byte) []byte {
	if len(b)%0x400 == 0 {
		return append(append([]byte(nil), b...), 0)
	}
	return b
}

// chatCommand handles "$" chat commands (newserv's convention). They are not
// relayed as chat; replies are ticker messages to the sender.
func (s *Session) chatCommand(text string) {
	reply := func(msg string) { s.send(protocol.CmdTextMessage, 0, protocol.HeaderText(0, msg)) }
	fields := strings.Fields(text)
	switch fields[0] {
	case "$warp", "$unlock":
	default:
		reply("unknown command " + fields[0] + " (try $warp <floor> or $unlock)")
		return
	}
	if !s.srv.Config.Get().Gameplay.AllowCheats {
		reply(fields[0] + " is disabled (gameplay.allow_cheats)")
		return
	}
	cid, floor, ok := s.srv.World.GameSlot(s.player)
	if !ok {
		reply(fields[0] + " only works in a game")
		return
	}
	switch fields[0] {
	case "$unlock":
		// Like newserv's $swsetall: the whole game gets the flags, so every
		// client agrees the fences are open.
		s.srv.logf("%s $unlock floor %d (%s)", s.name(), floor, protocol.FloorName(floor))
		payload := protocol.BuildUnlockFloor(uint8(floor))
		for _, m := range s.srv.World.RoomMembers(s.player, false) {
			m.Send(protocol.CmdLargeBcast, 0, payload)
		}
	case "$warp":
		to, err := strconv.Atoi(strings.Join(fields[1:], ""))
		if err != nil || to < 0 || to > 17 {
			reply("usage: $warp <floor 0-17> (1 = Forest 1)")
			return
		}
		s.srv.logf("%s $warp to floor %d (%s)", s.name(), to, protocol.FloorName(to))
		s.send(protocol.CmdTargetCommand, byte(cid), protocol.BuildWarp(uint16(to)))
	}
}
