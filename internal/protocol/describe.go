package protocol

import (
	"cmp"
	"encoding/hex"
	"fmt"
	"math"
	"strings"
)

// Describe explains a packet for humans: a one-line summary plus a list of
// annotated byte ranges. The dashboard's packet inspector shows the raw hex
// next to these fields and highlights the bytes of whichever field you point
// at, so every offset here counts from the first byte of the 4-byte header.
//
// The layouts are the same ones the encoders and parsers in structs.go and
// subcommands.go use (cross-checked against newserv's CommandFormats.hh);
// Describe never changes a packet, it only reads it.

// Field is one annotated span of a packet.
type Field struct {
	Off   int    `json:"o"`           // offset from the start of the header
	Len   int    `json:"l"`           // length in bytes
	Name  string `json:"n"`           // field name
	Value string `json:"v"`           // decoded value
	Note  string `json:"d,omitempty"` // what the field means
	Group string `json:"g,omitempty"` // header, entry 2, 6x40 Walk, ...: groups fields in the UI
}

// Span is a byte range, used for redaction.
type Span struct{ Off, Len int }

// Description is the result of Describe.
type Description struct {
	Summary string  `json:"summary"`
	Fields  []Field `json:"fields"`
	// Secret lists byte ranges (from the start of the header) that hold
	// credentials. The packet log overwrites them before storing the hex.
	Secret []Span `json:"-"`
	// More is set when the field list was cut short (very large packets).
	More bool `json:"more,omitempty"`
}

// maxFields bounds the annotation of one packet (a 6x05 unlock burst holds
// 256 subcommands; listing every one helps no one).
const maxFields = 96

type annotator struct {
	b     []byte // header + payload
	d     Description
	group string
}

// Decoders use payload-relative offsets so they read like the struct
// comments in structs.go; add stores them relative to the header.
func (a *annotator) has(off, n int) bool {
	return off >= 0 && n >= 0 && HeaderSize+off+n <= len(a.b)
}

func (a *annotator) add(off, n int, name, value, note string) {
	if len(a.d.Fields) >= maxFields {
		a.d.More = true
		return
	}
	a.d.Fields = append(a.d.Fields, Field{Off: HeaderSize + off, Len: n, Name: name, Value: value, Note: note, Group: a.group})
}

func (a *annotator) payload() []byte { return a.b[HeaderSize:] }

func (a *annotator) u8(off int, name, note string) byte {
	if !a.has(off, 1) {
		return 0
	}
	v := a.payload()[off]
	a.add(off, 1, name, fmt.Sprintf("%d (0x%02X)", v, v), note)
	return v
}

func (a *annotator) u16(off int, name, note string) uint16 {
	if !a.has(off, 2) {
		return 0
	}
	v := U16At(a.payload(), off)
	a.add(off, 2, name, fmt.Sprintf("%d (0x%04X)", v, v), note)
	return v
}

func (a *annotator) u32(off int, name, note string) uint32 {
	if !a.has(off, 4) {
		return 0
	}
	v := U32At(a.payload(), off)
	a.add(off, 4, name, fmt.Sprintf("%d (0x%08X)", v, v), note)
	return v
}

// x32 is a u32 that is an identifier or key, so only hex is useful.
func (a *annotator) x32(off int, name, note string) uint32 {
	if !a.has(off, 4) {
		return 0
	}
	v := U32At(a.payload(), off)
	a.add(off, 4, name, fmt.Sprintf("0x%08X", v), note)
	return v
}

// u32peek reads a u32 without adding a field (0 if out of range).
func (a *annotator) u32peek(off int) uint32 {
	if !a.has(off, 4) {
		return 0
	}
	return U32At(a.payload(), off)
}

func (a *annotator) f32(off int, name, note string) float32 {
	if !a.has(off, 4) {
		return 0
	}
	v := F32At(a.payload(), off)
	a.add(off, 4, name, fmtFloat(v), note)
	return v
}

func (a *annotator) text(off, n int, name, note string) string {
	if !a.has(off, 1) {
		return ""
	}
	if !a.has(off, n) {
		n = len(a.payload()) - off
	}
	s := StripColor(TextAt(a.payload(), off, n))
	a.add(off, n, name, quote(s), note)
	return s
}

func (a *annotator) raw(off, n int, name, note string) {
	if !a.has(off, 1) {
		return
	}
	if !a.has(off, n) {
		n = len(a.payload()) - off
	}
	a.add(off, n, name, fmt.Sprintf("%d bytes", n), note)
}

// secret annotates a credential: the value is masked here and the bytes are
// overwritten in the stored hex dump (see Description.Secret).
func (a *annotator) secret(off, n int, name string) {
	if !a.has(off, 1) {
		return
	}
	if !a.has(off, n) {
		n = len(a.payload()) - off
	}
	s := TextAt(a.payload(), off, n)
	a.add(off, n, name, quote(maskSecret(s)), "credential: masked in the dashboard and in the stored hex")
	a.d.Secret = append(a.d.Secret, Span{HeaderSize + off, n})
}

func (a *annotator) rest(off int, name, note string) {
	if a.has(off, 1) {
		a.raw(off, len(a.payload())-off, name, note)
	}
}

func (a *annotator) setFlagNote(note string) {
	if len(a.d.Fields) > 1 && a.d.Fields[1].Name == "flag" {
		a.d.Fields[1].Note = note
	}
}

func (a *annotator) summary(format string, args ...any) { a.d.Summary = fmt.Sprintf(format, args...) }

func maskSecret(s string) string {
	if s == "" {
		return ""
	}
	if len(s) <= 4 {
		return strings.Repeat("*", len(s))
	}
	return s[:2] + strings.Repeat("*", len(s)-4) + s[len(s)-2:]
}

func quote(s string) string {
	if len(s) > 120 {
		s = s[:117] + "..."
	}
	return fmt.Sprintf("%q", s)
}

func fmtFloat(v float32) string {
	if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
		return fmt.Sprint(v)
	}
	return fmt.Sprintf("%.2f", v)
}

// RawPacket rebuilds the bytes of a decrypted packet as they appear on the
// wire before encryption: header (command, flag, size) followed by payload.
func RawPacket(p Packet) []byte {
	b := make([]byte, HeaderSize+len(p.Payload))
	h := Header{Command: p.Command, Flag: p.Flag, Size: uint16(len(b))}.bytes()
	copy(b, h[:])
	copy(b[HeaderSize:], p.Payload)
	return b
}

// Describe annotates p, which travelled in direction dir.
func Describe(dir Direction, p Packet) Description {
	a := &annotator{b: RawPacket(p)}
	name := CommandName(p.Command)
	if name == "" {
		name = "unknown"
	}
	a.group = "header"
	a.d.Fields = append(a.d.Fields,
		Field{Off: 0, Len: 1, Name: "command", Value: fmt.Sprintf("0x%02X %s", p.Command, name), Note: "which packet this is", Group: "header"},
		Field{Off: 1, Len: 1, Name: "flag", Value: fmt.Sprintf("%d (0x%02X)", p.Flag, p.Flag), Note: "meaning depends on the command", Group: "header"},
		Field{Off: 2, Len: 2, Name: "size", Value: fmt.Sprintf("%d (0x%04X)", len(a.b), len(a.b)), Note: "little-endian, includes the header, padded to 4", Group: "header"},
	)
	a.group = ""
	describeBody(a, dir, p)
	if a.d.Summary == "" {
		if len(p.Payload) == 0 {
			a.summary("%s (no payload)", name)
		} else {
			a.summary("%s, %d payload bytes", name, len(p.Payload))
		}
	}
	return a.d
}

func describeBody(a *annotator, dir Direction, p Packet) {
	pl := p.Payload
	c2s := dir == ClientToServer
	switch p.Command {
	case CmdWelcome, CmdStartCrypt:
		a.text(0, 0x40, "copyright", "the client checks this text before accepting the server")
		sk := a.x32(0x40, "server_key", "seed of the cipher for everything the server sends from now on")
		ck := a.x32(0x44, "client_key", "seed of the cipher for everything the client sends from now on")
		a.text(0x48, len(pl)-0x48, "after_message", "free text, ignored by the client")
		a.summary("Start encryption: server key %08X, client key %08X (this packet is the last one sent in clear)", sk, ck)

	case CmdLoginCheck:
		if !c2s {
			a.setFlagNote("result: 0 OK, 1 register, 2 OK + save, 3 bad access key, 4 bad serial")
			a.summary("License check result %d (%s)", p.Flag, loginResult(p.Flag))
			return
		}
		a.text(0x00, 0x10, "v1_serial", "")
		a.secret(0x10, 0x10, "v1_access_key")
		serial := a.text(0x20, 0x10, "serial", "PSO Ver.2 serial number")
		a.secret(0x30, 0x10, "access_key")
		if a.has(0x40, 8) {
			a.add(0x40, 8, "hardware_id", fmt.Sprintf("%016X", U64BEAt(pl, 0x40)), "big-endian; the same 8 bytes as 9D's hardware ID")
		}
		a.x32(0x48, "sub_version", "client build")
		a.text(0x4C, 0x30, "serial_number2", "")
		a.secret(0x7C, 0x30, "access_key2")
		a.text(0xAC, 0x30, "email", "")
		a.summary("License check from serial %q", serial)

	case CmdLogin, CmdLoginV1:
		a.x32(0x00, "player_tag", "0x00010000 once a guild card is assigned")
		gc := a.u32(0x04, "guild_card", "0x0000FFFF from a fresh save: the server assigns the number")
		if a.has(0x08, 8) {
			a.add(0x08, 8, "hardware_id", fmt.Sprintf("%016X", U64BEAt(pl, 0x08)), "big-endian")
		}
		a.x32(0x10, "sub_version", "")
		a.u8(0x14, "extended", "1 when a 'meet user' block follows")
		a.u8(0x15, "language", "0 Japanese, 1 English, ...")
		a.raw(0x16, 2, "unused", "")
		a.text(0x18, 0x10, "v1_serial", "")
		a.secret(0x28, 0x10, "v1_access_key")
		serial := a.text(0x38, 0x10, "serial", "")
		a.secret(0x48, 0x10, "access_key")
		a.text(0x58, 0x30, "serial_number2", "")
		a.secret(0x88, 0x30, "access_key2")
		name := a.text(0xB8, 0x10, "character_name", "")
		a.rest(0xC8, "meet_user", "extended login data")
		a.summary("Login: %q (serial %q, guild card sent %d)", name, serial, gc)

	case CmdRegister:
		if c2s {
			a.secret(0, len(pl), "registration")
			a.summary("Registration request")
		} else {
			a.setFlagNote("1 = registration accepted")
			a.summary("Registration result %d", p.Flag)
		}

	case CmdClientConfig:
		a.x32(0, "player_tag", "")
		gc := a.u32(4, "guild_card", "the number the client uses for the rest of the session")
		a.summary("Your guild card number is %d", gc)

	case CmdShipSelect, CmdShipList, CmdBlockList, CmdGameList:
		if c2s {
			a.summary("Request %s", CommandName(p.Command))
			return
		}
		a.setFlagNote("number of menu entries after the title entry")
		var names []string
		for i, off := 0, 0; off+0x1C <= len(pl); i, off = i+1, off+0x1C {
			if i == 0 {
				a.group = "title entry"
			} else {
				a.group = fmt.Sprintf("entry %d", i)
			}
			a.x32(off, "menu_id", "echoed back by the client in 09/10")
			a.x32(off+4, "item_id", "")
			if p.Command == CmdGameList && i > 0 {
				a.u8(off+8, "difficulty_tag", "")
				a.u8(off+9, "num_players", "")
			} else {
				a.raw(off+8, 2, "unused", "")
			}
			n := a.text(off+0x0A, 0x10, "name", "")
			a.u8(off+0x1A, "episode", "")
			a.u8(off+0x1B, "flags", "0x02 = locked")
			if i > 0 {
				names = append(names, n)
			} else {
				defer func(t string) { a.summary("Menu %q: %s", t, strings.Join(names, ", ")) }(n)
			}
		}

	case CmdMenuInfo, CmdMenuSelect, CmdChangeLobby:
		menu := a.x32(0, "menu_id", "which menu the choice came from")
		item := a.u32(4, "item_id", "which entry was chosen")
		if p.Flag&0x02 != 0 {
			off := 8
			if p.Flag&0x01 != 0 {
				a.text(off, 0x10, "name", "")
				off += 0x10
			}
			a.text(off, 0x10, "password", "game password")
		}
		verb := map[byte]string{CmdMenuInfo: "Hovering", CmdMenuSelect: "Chose", CmdChangeLobby: "Lobby teleporter:"}[p.Command]
		a.summary("%s item %d of menu %08X", verb, item, menu)

	case CmdRedirect:
		if a.has(0, 4) {
			a.add(0, 4, "ip", fmt.Sprintf("%d.%d.%d.%d", pl[0], pl[1], pl[2], pl[3]), "big-endian, unlike everything else")
		}
		port := a.u16(4, "port", "little-endian")
		a.raw(6, 2, "unused", "")
		ip, _ := ParseRedirect(pl)
		a.summary("Reconnect to %v:%d (the client drops this connection)", ip, port)

	case CmdMessageBox, CmdShipInfo, CmdTextMessage, CmdChat:
		a.raw(0, 4, "unused", "")
		gc := a.u32(4, "guild_card", "sender (chat) or 0")
		text := a.text(8, len(pl)-8, "text", "NUL-terminated; $Cn = colour")
		switch {
		case p.Command == CmdChat && c2s:
			a.summary("Says %q", text)
		case p.Command == CmdChat:
			from, msg, _ := strings.Cut(text, "\t")
			a.summary("Chat from %s (GC %d): %q", from, gc, msg)
		default:
			a.summary("%s: %q", CommandName(p.Command), text)
		}

	case CmdLargeMessage, CmdQuestInfo, CmdLobbyName:
		if len(pl) == 0 {
			a.summary("Request %s", CommandName(p.Command))
			return
		}
		text := a.text(0, len(pl), "text", "NUL-terminated")
		a.summary("%s: %q", CommandName(p.Command), text)

	case CmdServerTime:
		if len(pl) == 0 {
			a.summary("Server time request")
			return
		}
		t := a.text(0, 0x19, "time", "YYYY:MM:DD: HH:MM:SS.000 (UTC)")
		a.summary("Server time %s", t)

	case CmdPlayerData, CmdLeaveGameReq:
		describeCharacter(a, 0)
		c, err := ParseCharacter(pl)
		if err == nil {
			verb := "Character data"
			if p.Command == CmdLeaveGameReq {
				verb = "Leaving game; character data"
			}
			a.summary("%s: %s Lv%d %s / %s, %d meseta, %d items", verb, c.Name, c.Level, c.ClassName(), c.SectionIDName(), c.Meseta, c.NumItems)
		}
		a.rest(CharacterRawSize, "records", "battle/challenge records and choice search config")

	case CmdJoinLobby, CmdAddToLobby, CmdAddToGame:
		a.setFlagNote("number of player entries")
		a.group = "lobby flags"
		a.u8(0, "client_id", "the receiver's slot (67) or the joiner's slot (68/65)")
		a.u8(1, "leader_id", "")
		a.u8(2, "disable_udp", "")
		lob := a.u8(3, "lobby_number", "0-based")
		blk := a.u8(4, "block_number", "")
		a.u8(5, "battle_mode", "")
		a.u8(6, "event", "lobby decoration")
		a.u8(7, "unused", "")
		a.x32(8, "random_seed", "")
		var names []string
		for i, off := 0, 0x0C; off+0x20 <= len(pl); i, off = i+1, off+0x20+CharacterRawSize {
			a.group = fmt.Sprintf("player %d", i)
			a.x32(off, "player_tag", "")
			a.u32(off+4, "guild_card", "")
			if a.has(off+8, 4) {
				a.add(off+8, 4, "ip", fmt.Sprintf("%d.%d.%d.%d", pl[off+8], pl[off+9], pl[off+10], pl[off+11]), "big-endian; unused by DCv2 (BoGoma sends 127.0.0.1)")
			}
			a.u32(off+12, "client_id", "slot in the room")
			names = append(names, a.text(off+16, 0x10, "name", ""))
			describeCharacter(a, off+0x20)
		}
		what := map[byte]string{CmdJoinLobby: "You joined", CmdAddToLobby: "Joined your lobby:", CmdAddToGame: "Joined your game:"}[p.Command]
		if p.Command == CmdJoinLobby {
			a.summary("%s block %d lobby %d with %s", what, blk, int(lob)+1, strings.Join(names, ", "))
		} else {
			a.summary("%s %s", what, strings.Join(names, ", "))
		}

	case CmdJoinGame:
		a.setFlagNote("number of players")
		var varied []string
		for f := 0; f < 16 && a.has(f*8, 8); f++ {
			if l, e := U32At(pl, f*8), U32At(pl, f*8+4); l|e != 0 {
				varied = append(varied, fmt.Sprintf("%s %d/%d", FloorName(f), l, e))
			}
		}
		note := "all layout 0"
		if len(varied) > 0 {
			note = "layout/entities: " + strings.Join(varied, ", ")
		}
		a.raw(0, 0x80, "variations", "16 x {layout, entities}: map variant per floor, "+note)
		var names []string
		for i := 0; i < 4; i++ {
			off := 0x80 + i*0x20
			if !a.has(off, 0x20) || U32At(pl, off+4) == 0 {
				continue
			}
			a.group = fmt.Sprintf("slot %d", i)
			a.x32(off, "player_tag", "")
			a.u32(off+4, "guild_card", "")
			a.raw(off+8, 4, "ip", "")
			a.u32(off+12, "client_id", "")
			names = append(names, a.text(off+16, 0x10, "name", ""))
		}
		a.group = "game flags"
		cid := a.u8(0x100, "client_id", "the receiver's slot")
		a.u8(0x101, "leader_id", "")
		a.u8(0x102, "disable_udp", "")
		diff := a.u8(0x103, "difficulty", "0 Normal, 1 Hard, 2 Very Hard, 3 Ultimate")
		a.u8(0x104, "battle_mode", "")
		a.u8(0x105, "event", "")
		sec := a.u8(0x106, "section_id", "decides the drop table")
		a.u8(0x107, "challenge_mode", "")
		a.x32(0x108, "random_seed", "shared by all players so enemies match")
		a.summary("You joined a game as client %d (difficulty %d, section %s) with %s", cid, diff, sectionName(sec), strings.Join(names, ", "))

	case CmdLeaveLobby, CmdLeaveGame:
		cid := a.u8(0, "client_id", "who left")
		lead := a.u8(1, "leader_id", "new leader")
		a.u8(2, "disable_udp", "")
		a.u8(3, "unused", "")
		a.summary("Client %d left, leader is now %d", cid, lead)

	case CmdLobbyList:
		a.setFlagNote("number of lobbies")
		for i, off := 0, 0; off+12 <= len(pl); i, off = i+1, off+12 {
			a.group = fmt.Sprintf("lobby %d", i+1)
			a.x32(off, "menu_id", "")
			a.u32(off+4, "item_id", "")
			a.raw(off+8, 4, "unused", "")
		}
		a.summary("Lobby teleporter list: %d lobbies", p.Flag)

	case CmdCreateGame:
		a.x32(0, "menu_id", "")
		a.x32(4, "item_id", "")
		name := a.text(8, 0x10, "name", "")
		a.text(0x18, 0x10, "password", "empty = open game")
		d := a.u8(0x28, "difficulty", "0 Normal ... 3 Ultimate")
		a.u8(0x29, "battle_mode", "")
		a.u8(0x2A, "challenge_mode", "")
		a.u8(0x2B, "episode", "")
		a.summary("Create game %q (difficulty %d)", name, d)

	case CmdQuestMenu:
		if c2s {
			a.summary("Open the quest counter")
			return
		}
		a.setFlagNote("number of entries")
		var names []string
		for i, off := 0, 0; off+0x98 <= len(pl); i, off = i+1, off+0x98 {
			a.group = fmt.Sprintf("entry %d", i)
			a.x32(off, "menu_id", "")
			a.x32(off+4, "item_id", "")
			names = append(names, a.text(off+8, 0x20, "name", ""))
			a.text(off+0x28, 0x70, "short_description", "")
		}
		a.summary("Quest menu: %s", strings.Join(names, ", "))

	case CmdOpenFile:
		a.setFlagNote("file index")
		a.text(0, 0x22, "name", "quest name shown while downloading")
		a.u8(0x22, "type", "")
		fn := a.text(0x23, 0x11, "filename", "")
		size := a.u32(0x34, "file_size", "bytes (PRS-compressed)")
		a.summary("Start download of %s (%d bytes)", fn, size)

	case CmdWriteFile:
		a.setFlagNote("chunk index (each chunk is 0x400 bytes)")
		fn := a.text(0, 0x10, "filename", "")
		n := 0
		if a.has(0x410, 4) {
			n = int(U32At(pl, 0x410))
		}
		a.raw(0x10, 0x400, "data", "PRS-compressed file data")
		a.u32(0x410, "data_size", "bytes of data used in this chunk")
		a.summary("%s chunk %d: %d bytes at offset 0x%X", fn, p.Flag, n, int(p.Flag)*0x400)

	case CmdRequestData:
		a.summary("Please send your character data (61)")
	case CmdEnableSave:
		a.summary("Memory card save allowed")
	case CmdSaveInfo:
		a.rest(0, "save_info", "save counter")
		a.summary("Save counter")
	case CmdPing:
		a.summary("Ping")
	case CmdDoneLoading:
		a.summary("Finished loading the game")
	case CmdDisconnect:
		a.summary("Client is disconnecting")
	case CmdTimeAccepted:
		a.summary("Server time accepted")
	case CmdQuestCancel:
		a.summary("Closed the quest menu")

	case CmdGameCommand, CmdTargetCommand, CmdLargeBcast, CmdLargeTarget:
		if p.Command == CmdTargetCommand || p.Command == CmdLargeTarget {
			a.setFlagNote("target client ID: the server forwards this to that slot only")
		}
		describeSubcommands(a, p)

	default:
		a.rest(0, "payload", "not decoded by BoGoma")
	}
}

func loginResult(f byte) string {
	switch f {
	case LoginOK:
		return "OK"
	case LoginNeedsRegister:
		return "needs registration"
	case LoginOKSave:
		return "OK, save to memory card"
	case LoginBadAccessKey:
		return "bad access key"
	case LoginBadSerialNumber:
		return "bad serial number"
	}
	return "?"
}

func sectionName(id byte) string {
	if int(id) < len(SectionIDNames) {
		return SectionIDNames[id]
	}
	return fmt.Sprintf("0x%02X", id)
}

// describeCharacter annotates the 0x41C character block at payload offset base.
func describeCharacter(a *annotator, base int) {
	if !a.has(base, 1) {
		return
	}
	g := a.group
	if g == "" {
		a.group = "inventory"
	}
	n := a.u8(base+offNumItems, "num_items", "")
	a.raw(base+offItems, 30*0x1C, "items", fmt.Sprintf("30 slots of 0x1C bytes, %d used", n))
	if g == "" {
		a.group = "stats"
	}
	a.u16(base+offATP, "ATP", "")
	a.u16(base+offMST, "MST", "")
	a.u16(base+offEVP, "EVP", "")
	a.u16(base+offHP, "HP stat", "not the HP pool")
	a.u16(base+offDFP, "DFP", "")
	a.u16(base+offATA, "ATA", "")
	a.u16(base+offLCK, "LCK", "")
	if a.has(base+offLevel, 4) {
		lv := U32At(a.payload(), base+offLevel)
		a.add(base+offLevel, 4, "level", fmt.Sprintf("%d (shown as %d)", lv, lv+1), "zero-based")
	}
	a.u32(base+offEXP, "exp", "")
	a.u32(base+offMeseta, "meseta", "")
	if g == "" {
		a.group = "appearance"
	}
	a.text(base+offName, 0x10, "name", "")
	if a.has(base+offSectionID, 1) {
		s := a.payload()[base+offSectionID]
		a.add(base+offSectionID, 1, "section_id", fmt.Sprintf("%d %s", s, sectionName(s)), "")
	}
	if a.has(base+offClass, 1) {
		c := a.payload()[base+offClass]
		name := fmt.Sprintf("0x%02X", c)
		if int(c) < len(ClassNames) {
			name = ClassNames[c]
		}
		a.add(base+offClass, 1, "class", fmt.Sprintf("%d %s", c, name), "")
	}
	a.group = g
}

// subcommandNames covers the 6x subcommands BoGoma annotates. The rest are
// relayed untouched and shown as 6xNN.
var subcommandNames = map[byte]string{
	SubWriteSwitchFlag: "WriteSwitchFlag", SubSendGuildCard: "SendGuildCard", SubSymbolChat: "SymbolChat",
	SubEnemyState: "EnemyHit", SubSetFloor: "SetFloor", SubSetPosition20: "SetPosition", SubInterLevelWarp: "InterLevelWarp",
	SubChangeHP: "ChangeHP", SubChangeLevel: "LevelUp", SubStopMoving: "StopMoving", SubSetPosition: "SetPosition",
	SubWalk: "Walk", SubRun: "Run", SubAttack1: "Attack", SubAttack2: "Attack", SubAttack3: "Attack",
	SubCastTech: "CastTech", SubHitMinor: "HitByEnemy", SubHitMajor: "HitByEnemy (heavy)", SubPlayerDied: "PlayerDied",
	SubPlayerRevivable: "PlayerRevivable", SubPlayerRevived: "PlayerRevived", SubLobbyAnimation: "LobbyAnimation",
	SubWordSelect: "WordSelect", SubWarp: "Warp",
	SubDeleteItem: "DeleteItem", SubPlayerDrop: "PlayerDropItem", SubPickUp: "PickUpItem", SubPickUpRequest: "PickUpRequest",
	SubDropStacked: "DropStackedItem", SubDropItem: "DropItem", SubDropRequest: "DropRequest", SubSyncPlayer: "SyncPlayer",
}

func describeSubcommands(a *annotator, p Packet) {
	subs := SplitSubcommands(p.Payload)
	off := 0
	var parts []string
	counts := map[string]int{}
	for _, s := range subs {
		name := subcommandNames[s.Num]
		if name == "" {
			name = "?"
		}
		label := fmt.Sprintf("6x%02X %s", s.Num, name)
		if counts[label] == 0 {
			parts = append(parts, label)
		}
		counts[label]++
		a.group = label
		a.add(off, 1, "subcommand", label, "")
		if s.Data[1] == 0 && len(s.Data) >= 8 {
			a.add(off+1, 1, "size", "0 (extended)", "real size follows at +4")
		} else {
			a.add(off+1, 1, "size", fmt.Sprintf("%d words = %d bytes", s.Data[1], int(s.Data[1])*4), "size of this subcommand in 4-byte words")
		}
		sum := describeSub(a, off, s)
		if len(subs) == 1 && sum != "" {
			a.d.Summary = sum
		}
		off += len(s.Data)
	}
	if a.d.Summary == "" {
		for i, l := range parts {
			if counts[l] > 1 {
				parts[i] = fmt.Sprintf("%d x %s", counts[l], l)
			}
		}
		a.summary("%s", strings.Join(parts, ", "))
	}
	a.group = ""
}

// describeSub annotates one subcommand at payload offset base and returns a
// summary of it.
func describeSub(a *annotator, base int, s Subcommand) string {
	d := s.Data
	if sum, ok := describeEnemySync(a, base, s); ok {
		return sum
	}
	switch s.Num {
	case SubEnemyState:
		a.u16(base+2, "entity_id", "0x1000 + enemy index")
		idx := a.u16(base+4, "enemy_index", "index in the quest/map enemy list")
		dmg := a.u16(base+6, "total_damage", "running total: the server diffs it to get per-hit damage")
		fl := a.x32(base+8, "game_flags", cmp.Or(EnemyFlagText(a.u32peek(base+8)), "no flags (0x800 = dead)"))
		h := EnemyHit{Flags: fl}
		state := ""
		if t := EnemyFlagText(fl &^ EnemyFlagDead); t != "" {
			state = " (" + t + ")"
		}
		if h.Dead() {
			return fmt.Sprintf("Enemy #%d hit, total damage %d: DEAD%s", idx, dmg, state)
		}
		return fmt.Sprintf("Enemy #%d hit, total damage %d%s", idx, dmg, state)
	case SubHitMinor, SubHitMajor:
		cid := a.u16(base+2, "client_id", "")
		a.u16(base+4, "angle", "")
		hp := a.u16(base+6, "current_hp", "HP after the hit")
		a.f32(base+8, "velocity_x", "")
		a.f32(base+12, "velocity_z", "")
		return fmt.Sprintf("Client %d hit by an enemy, HP now %d", cid, hp)
	case SubPlayerDied:
		cid := a.u16(base+2, "client_id", "")
		return fmt.Sprintf("Client %d died", cid)
	case SubPlayerRevived, SubPlayerRevivable:
		cid := a.u16(base+2, "client_id", "")
		return fmt.Sprintf("Client %d %s", cid, subcommandNames[s.Num])
	case SubStopMoving, SubSetPosition:
		cid := a.u16(base+2, "client_id", "")
		a.u16(base+4, "unknown", "")
		a.u16(base+6, "unknown", "")
		fl := a.u16(base+8, "floor", "")
		a.u16(base+10, "unknown", "")
		x := a.f32(base+0x0C, "x", "")
		y := a.f32(base+0x10, "y", "")
		z := a.f32(base+0x14, "z", "")
		return fmt.Sprintf("Client %d %s at (%s, %s, %s) on %s", cid, subcommandNames[s.Num], fmtFloat(x), fmtFloat(y), fmtFloat(z), FloorName(int(int16(fl))))
	case SubSetPosition20:
		cid := a.u16(base+2, "client_id", "")
		fl := a.u32(base+4, "floor", "")
		x := a.f32(base+8, "x", "")
		y := a.f32(base+12, "y", "")
		z := a.f32(base+16, "z", "")
		return fmt.Sprintf("Client %d at (%s, %s, %s) on %s", cid, fmtFloat(x), fmtFloat(y), fmtFloat(z), FloorName(int(int32(fl))))
	case SubWalk, SubRun:
		cid := a.u16(base+2, "client_id", "")
		x := a.f32(base+4, "x", "")
		z := a.f32(base+8, "z", "")
		return fmt.Sprintf("Client %d %s to (%s, %s)", cid, strings.ToLower(subcommandNames[s.Num]), fmtFloat(x), fmtFloat(z))
	case SubSetFloor, SubInterLevelWarp:
		cid := a.u16(base+2, "client_id", "")
		fl := a.u32(base+4, "floor", "")
		return fmt.Sprintf("Client %d now on %s", cid, FloorName(int(int32(fl))))
	case SubWarp:
		a.u16(base+2, "unused", "")
		fl := a.u16(base+4, "floor", "")
		return fmt.Sprintf("Warp to %s", FloorName(int(fl)))
	case SubWriteSwitchFlag:
		a.u16(base+2, "entity_id", "0xFFFF = no object")
		a.u16(base+4, "client_id", "")
		flag := a.u16(base+8, "switch_flag", "")
		fl := a.u8(base+10, "floor", "")
		a.u8(base+11, "flags", "1 = set, 2 = play unlock sound")
		return fmt.Sprintf("Set switch flag %d on %s", flag, FloorName(int(fl)))
	case SubSendGuildCard:
		a.x32(base+4, "player_tag", "")
		gc := a.u32(base+8, "guild_card", "")
		name := a.text(base+0x0C, 0x18, "name", "")
		a.text(base+0x24, 0x48, "description", "")
		a.u8(base+0x7F, "section_id", "")
		a.u8(base+0x80, "class", "")
		return fmt.Sprintf("Guild card %d (%s)", gc, name)
	case SubDropItem, SubDropStacked:
		dr, ok := s.ItemDrop()
		if !ok {
			break
		}
		off := 0x10
		if s.Num == SubDropItem {
			a.u8(base+4, "floor", "")
			a.u8(base+5, "source", "1 = enemy, 2 = box")
			a.u16(base+6, "entity", "enemy index or object number")
			off = 0x14
		} else {
			a.u16(base+4, "floor", "")
		}
		a.f32(base+8, "x", "")
		a.f32(base+12, "z", "")
		a.raw(base+off, 12, "item_data1", "item code: type, kind, index, then grind/special/stack")
		a.x32(base+off+12, "item_id", "")
		a.u32(base+off+16, "item_data2", "meseta amount for meseta")
		what := "an item"
		if dr.Item.Meseta() {
			what = fmt.Sprintf("%d Meseta", dr.Item.Amount)
		}
		from := map[int]string{DropFromEnemy: " from an enemy", DropFromBox: " from a box"}[dr.Source]
		return fmt.Sprintf("%s (id %08X) dropped%s on %s", what, dr.Item.ID, from, FloorName(dr.Floor))
	case SubPlayerDrop:
		pd, ok := s.PlayerDrop()
		if !ok {
			break
		}
		a.u16(base+2, "client_id", "")
		a.u16(base+6, "floor", "")
		a.x32(base+8, "item_id", "")
		a.f32(base+12, "x", "")
		a.f32(base+16, "y", "")
		a.f32(base+20, "z", "")
		return fmt.Sprintf("Client %d put item %08X down on %s", pd.ClientID, pd.ItemID, FloorName(pd.Floor))
	case SubPickUp:
		pu, ok := s.PickUp()
		if !ok {
			break
		}
		a.u16(base+4, "client_id", "who picked it up")
		a.u16(base+6, "floor", "")
		a.x32(base+8, "item_id", "")
		return fmt.Sprintf("Client %d picked up item %08X", pu.ClientID, pu.ItemID)
	case SubSyncPlayer:
		ps, ok := s.PlayerSync()
		if !ok {
			break
		}
		a.u16(base+2, "client_id", "")
		a.u32(base+4, "size", "extended header: size in bytes")
		a.f32(base+0x10, "x", "")
		a.f32(base+0x14, "y", "")
		a.f32(base+0x18, "z", "")
		a.u16(base+0x2A, "current_hp", "HP right now (character data has only the HP stat)")
		return fmt.Sprintf("Client %d describes itself to a newcomer: %d HP", ps.ClientID, ps.CurrentHP)
	case SubChangeLevel:
		cid := a.u16(base+2, "client_id", "")
		a.raw(base+4, len(d)-4, "stats", "new stats and level")
		return fmt.Sprintf("Client %d levelled up", cid)
	default:
		if len(d) >= 4 {
			a.u16(base+2, "client_id", "usually the sender's slot")
		}
		if len(d) > 4 {
			a.raw(base+4, len(d)-4, "data", "relayed untouched")
		}
		return ""
	}
	// A known subcommand too short to decode.
	if len(d) > 4 {
		a.raw(base+4, len(d)-4, "data", "too short for its layout")
	}
	return ""
}

// HexDump formats b as lowercase hex without separators (the JSON form the
// dashboard expects).
func HexDump(b []byte) string { return hex.EncodeToString(b) }

// identityFields are fields that identify a console or a licence without
// being credentials. Saved recordings blank them too (see Redact).
var identityFields = map[string]bool{"serial": true, "v1_serial": true, "serial_number2": true, "email": true, "hardware_id": true}

// Redact returns the framed packet (header + payload) with credentials
// overwritten by '*'. With identity set it also blanks serial numbers,
// hardware IDs and e-mail addresses, for copies kept on disk. Only the
// login-gate commands carry these, so other packets are copied without
// being decoded.
func Redact(dir Direction, p Packet, identity bool) []byte {
	raw := RawPacket(p)
	if dir != ClientToServer {
		return raw
	}
	switch p.Command {
	case CmdLoginCheck, CmdLogin, CmdLoginV1, CmdRegister:
	default:
		return raw
	}
	d := Describe(dir, p)
	spans := d.Secret
	if identity {
		for _, f := range d.Fields {
			if identityFields[f.Name] {
				spans = append(spans, Span{f.Off, f.Len})
			}
		}
	}
	for _, s := range spans {
		for i := s.Off; i < s.Off+s.Len && i < len(raw); i++ {
			if raw[i] != 0 {
				raw[i] = '*'
			}
		}
	}
	return raw
}
