package protocol

import (
	"encoding/binary"
	"fmt"
	"math"
	"net"
	"time"
)

// Builder appends little-endian fields to a byte slice. It keeps encoders
// short and makes struct offsets easy to follow when reading the code.
type Builder struct{ B []byte }

func (b *Builder) U8(v byte) *Builder { b.B = append(b.B, v); return b }
func (b *Builder) U16(v uint16) *Builder {
	b.B = binary.LittleEndian.AppendUint16(b.B, v)
	return b
}
func (b *Builder) U32(v uint32) *Builder {
	b.B = binary.LittleEndian.AppendUint32(b.B, v)
	return b
}
func (b *Builder) BE32(v uint32) *Builder {
	b.B = binary.BigEndian.AppendUint32(b.B, v)
	return b
}
func (b *Builder) F32(v float32) *Builder { return b.U32(math.Float32bits(v)) }
func (b *Builder) Bytes(p []byte) *Builder {
	b.B = append(b.B, p...)
	return b
}
func (b *Builder) Text(s string, n int) *Builder { return b.Bytes(FixedText(s, n)) }
func (b *Builder) Zero(n int) *Builder {
	b.B = append(b.B, make([]byte, n)...)
	return b
}

// Len returns the number of bytes written so far.
func (b *Builder) Len() int { return len(b.B) }

// u16/u32 readers that tolerate short buffers (returning 0) so a malformed
// client packet can never crash the server.
func U16At(p []byte, off int) uint16 {
	if off+2 > len(p) {
		return 0
	}
	return binary.LittleEndian.Uint16(p[off:])
}
func U32At(p []byte, off int) uint32 {
	if off+4 > len(p) {
		return 0
	}
	return binary.LittleEndian.Uint32(p[off:])
}
func F32At(p []byte, off int) float32 { return math.Float32frombits(U32At(p, off)) }
func TextAt(p []byte, off, n int) string {
	if off >= len(p) {
		return ""
	}
	end := off + n
	if end > len(p) {
		end = len(p)
	}
	return DecodeText(p[off:end])
}

// ---------------------------------------------------------------------------
// 0x17 / 0x02: Welcome (start encryption). Size 0x48 + optional after-message.

// Copyright strings the client checks for. The login-server variant (0x17)
// must say "Port Map"; every later server (0x02) must say "Lobby Server".
const (
	CopyrightLogin = "DreamCast Port Map. Copyright SEGA Enterprises. 1999"
	CopyrightLobby = "DreamCast Lobby Server. Copyright SEGA Enterprises. 1999"
	afterMessage   = "BoGoma is an educational server, not affiliated with SEGA or SONICTEAM."
)

// Welcome builds the payload of 0x17/0x02.
//
//	0x00 char[0x40] copyright
//	0x40 u32        server_key  (seed for data the SERVER sends)
//	0x44 u32        client_key  (seed for data the CLIENT sends)
//	0x48 ...        free text the client ignores
func Welcome(copyright string, serverKey, clientKey uint32) []byte {
	b := &Builder{}
	b.Text(copyright, 0x40).U32(serverKey).U32(clientKey)
	b.Text(afterMessage, 0xC0)
	return b.B
}

// ParseWelcome extracts the keys (used by the mock client).
func ParseWelcome(p []byte) (copyright string, serverKey, clientKey uint32, err error) {
	if len(p) < 0x48 {
		return "", 0, 0, fmt.Errorf("welcome too short (%d)", len(p))
	}
	return TextAt(p, 0, 0x40), U32At(p, 0x40), U32At(p, 0x44), nil
}

// ---------------------------------------------------------------------------
// 0x9A (C->S): initial login. Size 0xDC.
//
//	0x00 char v1_serial[0x10], v1_access_key[0x10]
//	0x20 char serial[0x10], access_key[0x10]
//	0x40 u64  hardware ID (big-endian; the same 8 bytes as 9D's 0x08)
//	0x48 u32  sub_version
//	0x4C char serial_number2[0x30] ...
//
// 9A carries no guild card number: a real PSO Ver.2 client puts its
// hardware ID at 0x40 (captured: 00 00 50 61 A4 60 DB 56), so reading a
// guild card there hands out garbage. The number comes from 9D.

type LoginCheck struct {
	V1Serial, V1AccessKey string
	Serial, AccessKey     string
	Hardware              uint64
	SubVersion            uint32
	HardwareID            string // serial_number2 on DCv2
	Email                 string
}

func ParseLoginCheck(p []byte) LoginCheck {
	return LoginCheck{
		V1Serial:    TextAt(p, 0x00, 0x10),
		V1AccessKey: TextAt(p, 0x10, 0x10),
		Serial:      TextAt(p, 0x20, 0x10),
		AccessKey:   TextAt(p, 0x30, 0x10),
		Hardware:    U64BEAt(p, 0x40),
		SubVersion:  U32At(p, 0x48),
		HardwareID:  TextAt(p, 0x4C, 0x30),
		Email:       TextAt(p, 0xAC, 0x30),
	}
}

func BuildLoginCheck(l LoginCheck) []byte {
	b := &Builder{}
	b.Text(l.V1Serial, 0x10).Text(l.V1AccessKey, 0x10).Text(l.Serial, 0x10).Text(l.AccessKey, 0x10)
	b.B = binary.BigEndian.AppendUint64(b.B, l.Hardware)
	b.U32(l.SubVersion)
	b.Text(l.HardwareID, 0x30).Text(l.AccessKey, 0x30).Text(l.Email, 0x30)
	return b.B
}

// ---------------------------------------------------------------------------
// 0x9D (C->S): DCv2 login. Size 0xC8 (0x12C when extended with "meet user").

type Login struct {
	PlayerTag     uint32
	GuildCard     uint32 // 0x0000FFFF from a fresh PSO Ver.2 save (see world.UnsetGuildCard)
	HardwareID    uint64
	SubVersion    uint32
	Extended      bool
	Language      byte
	Serial        string
	AccessKey     string
	CharacterName string
}

func ParseLogin(p []byte) Login {
	hw := U64BEAt(p, 0x08)
	l := Login{
		PlayerTag:     U32At(p, 0x00),
		GuildCard:     U32At(p, 0x04),
		HardwareID:    hw,
		SubVersion:    U32At(p, 0x10),
		Serial:        TextAt(p, 0x38, 0x10),
		AccessKey:     TextAt(p, 0x48, 0x10),
		CharacterName: CleanName([]byte(TextAt(p, 0xB8, 0x10))),
	}
	if len(p) > 0x15 {
		l.Extended = p[0x14] != 0
		l.Language = p[0x15]
	}
	return l
}

func BuildLogin(l Login) []byte {
	b := &Builder{}
	b.U32(0x00010000).U32(l.GuildCard)
	b.B = binary.BigEndian.AppendUint64(b.B, l.HardwareID)
	b.U32(l.SubVersion).U8(0).U8(l.Language).Zero(2)
	b.Text("", 0x10).Text("", 0x10).Text(l.Serial, 0x10).Text(l.AccessKey, 0x10)
	b.Text(fmt.Sprintf("%012X", l.HardwareID), 0x30).Text(l.AccessKey, 0x30)
	b.Text(l.CharacterName, 0x10)
	return b.B
}

// ---------------------------------------------------------------------------
// 0x04 (S->C): set guild card number. Size 8.

func ClientConfig(guildCard uint32) []byte {
	return (&Builder{}).U32(0x00010000).U32(guildCard).B
}

// ---------------------------------------------------------------------------
// 0x07 / 0xA0 / 0xA1 / 0x08: menus. Each entry is 0x1C bytes:
//
//	0x00 u32  menu_id
//	0x04 u32  item_id
//	0x08 u8   difficulty_tag  (game list only)
//	0x09 u8   num_players     (game list only)
//	0x0A char name[0x10]
//	0x1A u8   episode / v2-only flag
//	0x1B u8   flags (0x02 = locked)
//
// The FIRST entry is a title entry: it is not shown as a choice and header.flag
// counts only the remaining entries. Its name becomes the ship name shown in
// the lobby HUD (unless it begins with "BLOCK").

type MenuItem struct {
	MenuID, ItemID uint32
	Name           string
	Difficulty     byte
	Players        byte
	Flags          byte
}

// Menu returns (flag, payload) for a menu command.
func Menu(title string, menuID uint32, items []MenuItem) (byte, []byte) {
	b := &Builder{}
	b.U32(menuID).U32(0xFFFFFFFF).U8(0x04).U8(0).Text(title, 0x10).U8(0).U8(0)
	for _, it := range items {
		b.U32(it.MenuID).U32(it.ItemID).U8(it.Difficulty).U8(it.Players).Text(AddColor(it.Name), 0x10).U8(0).U8(it.Flags)
	}
	return byte(len(items)), b.B
}

// ParseMenu decodes a menu (used by the mock client).
func ParseMenu(flag byte, p []byte) (title string, items []MenuItem) {
	for off := 0; off+0x1C <= len(p); off += 0x1C {
		it := MenuItem{
			MenuID: U32At(p, off), ItemID: U32At(p, off+4),
			Difficulty: p[off+8], Players: p[off+9],
			Name: StripColor(TextAt(p, off+0x0A, 0x10)), Flags: p[off+0x1B],
		}
		if off == 0 {
			title = it.Name
			continue
		}
		items = append(items, it)
	}
	return
}

// MenuSelection is 0x10 / 0x09 / 0x84 (C->S): menu_id, item_id (+ optional name/password).
type MenuSelection struct {
	MenuID, ItemID uint32
	Password       string
}

func ParseMenuSelection(flag byte, p []byte) MenuSelection {
	m := MenuSelection{MenuID: U32At(p, 0), ItemID: U32At(p, 4)}
	if flag&0x02 != 0 {
		off := 8
		if flag&0x01 != 0 {
			off += 0x10
		}
		m.Password = TextAt(p, off, 0x10)
	}
	return m
}

func BuildMenuSelection(menuID, itemID uint32) []byte {
	return (&Builder{}).U32(menuID).U32(itemID).B
}

// ---------------------------------------------------------------------------
// 0x19 (S->C): reconnect. Size 8. NOTE: the IPv4 address is BIG-endian while
// the port is little-endian.

func Redirect(ip net.IP, port uint16) []byte {
	ip4 := ip.To4()
	if ip4 == nil {
		ip4 = net.IPv4(127, 0, 0, 1).To4()
	}
	return (&Builder{}).Bytes(ip4).U16(port).U16(0).B
}

func ParseRedirect(p []byte) (net.IP, uint16) {
	if len(p) < 6 {
		return nil, 0
	}
	return net.IPv4(p[0], p[1], p[2], p[3]), U16At(p, 4)
}

// ---------------------------------------------------------------------------
// Text commands. 0x01, 0x06, 0x11, 0xB0 have an 8-byte header (unused u32,
// guild card u32) followed by NUL-terminated text. 0x1A and 0xA3 are bare text.

func HeaderText(guildCard uint32, text string) []byte {
	b := &Builder{}
	b.U32(0).U32(guildCard).Bytes(EncodeText(AddColor(text))).U8(0)
	return b.B
}

func BareText(text string) []byte {
	return append(EncodeText(AddColor(text)), 0)
}

// ParseHeaderText returns (guild card, text) for 0x06 etc.
func ParseHeaderText(p []byte) (uint32, string) {
	if len(p) < 8 {
		return 0, ""
	}
	return U32At(p, 4), DecodeText(p[8:])
}

// ServerTime is the B1 payload: "YYYY:MM:DD: HH:MM:SS.000" + 3 flag bytes.
func ServerTime(t time.Time) []byte {
	b := &Builder{}
	b.Text(t.UTC().Format("2006:01:02: 15:04:05.000"), 0x19).U8(0).U8(0).U8(0)
	return b.B
}

// ---------------------------------------------------------------------------
// 0x83 (S->C): lobby list, 0x0C bytes per entry; DCv2 expects 15 entries.

func LobbyList(menuID uint32, count int) (byte, []byte) {
	b := &Builder{}
	for i := 1; i <= count; i++ {
		b.U32(menuID).U32(uint32(i)).U32(0)
	}
	return byte(count), b.B
}

// ---------------------------------------------------------------------------
// Player data. 0x61 (C->S) on DCv2 is 0x4F0 bytes:
//
//	0x000 PlayerInventory (0x34C) = 4-byte header + 30 x 0x1C item slots
//	0x34C PlayerDispData  (0xD0)  = stats(0x24) + visual(0x50) + config(0x48) + techs(0x14)
//	0x41C records / choice search config (not needed by BoGoma)
//
// The first 0x41C bytes (inventory + disp) are exactly what the lobby/game
// join commands echo to other players, so we keep them verbatim.

const (
	InventorySize    = 0x34C
	DispDataSize     = 0xD0
	CharacterRawSize = InventorySize + DispDataSize // 0x41C
)

// Offsets inside the 0x41C character block.
const (
	offNumItems    = 0x000
	offItems       = 0x004
	offStats       = InventorySize        // 0x34C
	offATP         = offStats + 0x00      // u16
	offMST         = offStats + 0x02      // u16
	offEVP         = offStats + 0x04      // u16
	offHP          = offStats + 0x06      // u16 (HP stat, not current HP)
	offDFP         = offStats + 0x08      // u16
	offATA         = offStats + 0x0A      // u16
	offLCK         = offStats + 0x0C      // u16
	offLevel       = offStats + 0x18      // u32, zero-based
	offEXP         = offStats + 0x1C      // u32
	offMeseta      = offStats + 0x20      // u32
	offVisual      = offStats + 0x24      // 0x370
	offName        = offVisual + 0x00     // char[0x10]
	offNameColor   = offVisual + 0x10 + 8 // u32 ARGB
	offSectionID   = offVisual + 0x10 + 0x20
	offClass       = offVisual + 0x10 + 0x21
	offCostume     = offVisual + 0x10 + 0x28
	offProportionX = offVisual + 0x10 + 0x38 // f32
	offProportionY = offVisual + 0x10 + 0x3C // f32
)

// ClassNames indexes char_class on v1/v2.
var ClassNames = []string{"HUmar", "HUnewearl", "HUcast", "RAmar", "RAcast", "RAcaseal", "FOmarl", "FOnewm", "FOnewearl"}

// SectionIDNames indexes section_id.
var SectionIDNames = []string{"Viridia", "Greenill", "Skyly", "Bluefull", "Purplenum", "Pinkal", "Redria", "Oran", "Yellowboze", "Whitill"}

// Character is the parsed summary of a 61 command.
type Character struct {
	Name                             string
	Class                            byte
	SectionID                        byte
	Level                            uint32 // 1-based for display
	EXP                              uint32
	Meseta                           uint32
	ATP, MST, EVP, HP, DFP, ATA, LCK uint16
	NumItems                         int
	Items                            []Item
	Look                             Appearance
	Raw                              []byte // 0x41C bytes: inventory + disp, echoed in lobby joins
}

// Appearance is the character-creation look (PlayerVisualConfig in newserv,
// offsets from the shared block at disp+0x10): which model parts and
// colours the client builds the character from.
type Appearance struct {
	NameColor   uint32    `json:"name_color"` // ARGB
	ClassFlags  uint32    `json:"class_flags"`
	Costume     uint16    `json:"costume"`
	Skin        uint16    `json:"skin"`
	Face        uint16    `json:"face"`
	Head        uint16    `json:"head"`
	Hair        uint16    `json:"hair"`
	HairRGB     [3]uint16 `json:"hair_rgb"`
	ProportionX float32   `json:"proportion_x"` // build, 0 (slim) .. 1 (broad)
	ProportionY float32   `json:"proportion_y"` // height, 0 (short) .. 1 (tall)
}

// ItemCategory names an item's kind from the first bytes of data1.
func (it Item) Category() string {
	switch it.Data1[0] {
	case 0:
		return "Weapon"
	case 1:
		switch it.Data1[1] {
		case 1:
			return "Armor"
		case 2:
			return "Shield"
		case 3:
			return "Unit"
		}
		return "Armor"
	case 2:
		return "Mag"
	case 3:
		return "Tool"
	case 4:
		return "Meseta"
	}
	return "Unknown"
}

// Item is one inventory slot (12 bytes of data1 identify the item).
type Item struct {
	Data1    [12]byte
	ID       uint32
	Data2    [4]byte
	Equipped bool
}

// Raw is the item's 20 bytes in the order items are sent on the wire:
// data1, item ID, data2.
func (it Item) Raw() [20]byte {
	return FloorItem{Data1: it.Data1, ID: it.ID, Data2: it.Data2}.Raw()
}

func (c Character) ClassName() string {
	if int(c.Class) < len(ClassNames) {
		return ClassNames[c.Class]
	}
	return fmt.Sprintf("Class%02X", c.Class)
}

func (c Character) SectionIDName() string {
	if int(c.SectionID) < len(SectionIDNames) {
		return SectionIDNames[c.SectionID]
	}
	return fmt.Sprintf("Sec%02X", c.SectionID)
}

// ParseCharacter decodes a 61/98 payload.
func ParseCharacter(p []byte) (Character, error) {
	if len(p) < CharacterRawSize {
		return Character{}, fmt.Errorf("character data too short: %d < %d", len(p), CharacterRawSize)
	}
	raw := append([]byte(nil), p[:CharacterRawSize]...)
	c := Character{
		Name:      CleanName(raw[offName : offName+0x10]),
		Class:     raw[offClass],
		SectionID: raw[offSectionID],
		Level:     U32At(raw, offLevel) + 1,
		EXP:       U32At(raw, offEXP),
		Meseta:    U32At(raw, offMeseta),
		ATP:       U16At(raw, offATP), MST: U16At(raw, offMST), EVP: U16At(raw, offEVP),
		HP: U16At(raw, offHP), DFP: U16At(raw, offDFP), ATA: U16At(raw, offATA), LCK: U16At(raw, offLCK),
		NumItems: int(raw[offNumItems]),
		Raw:      raw,
	}
	sh := offVisual + 0x10
	c.Look = Appearance{
		NameColor: U32At(raw, sh+0x08), ClassFlags: U32At(raw, sh+0x24),
		Costume: U16At(raw, sh+0x28), Skin: U16At(raw, sh+0x2A), Face: U16At(raw, sh+0x2C), Head: U16At(raw, sh+0x2E),
		Hair: U16At(raw, sh+0x30), HairRGB: [3]uint16{U16At(raw, sh+0x32), U16At(raw, sh+0x34), U16At(raw, sh+0x36)},
		ProportionX: clamp01(math.Float32frombits(U32At(raw, offProportionX))),
		ProportionY: clamp01(math.Float32frombits(U32At(raw, offProportionY))),
	}
	if c.NumItems > 30 {
		c.NumItems = 30
	}
	for i := 0; i < c.NumItems; i++ {
		base := offItems + i*0x1C
		var it Item
		it.Equipped = U32At(raw, base+4)&8 != 0
		copy(it.Data1[:], raw[base+8:base+20])
		it.ID = U32At(raw, base+20)
		copy(it.Data2[:], raw[base+24:base+28])
		c.Items = append(c.Items, it)
	}
	return c, nil
}

// NewCharacterRaw builds a plausible 0x41C character block (used by the mock
// client and by tests).
func NewCharacterRaw(name string, class, sectionID byte, level uint32, meseta uint32) []byte {
	raw := make([]byte, CharacterRawSize)
	raw[offNumItems] = 1
	// One equipped Saber (data1 00 01 00 ...).
	binary.LittleEndian.PutUint32(raw[offItems+4:], 8)
	raw[offItems+0] = 1 // state = present
	raw[offItems+8+1] = 0x01
	binary.LittleEndian.PutUint32(raw[offItems+20:], 0x00010000)
	binary.LittleEndian.PutUint16(raw[offATP:], 50)
	binary.LittleEndian.PutUint16(raw[offMST:], 20)
	binary.LittleEndian.PutUint16(raw[offEVP:], 40)
	binary.LittleEndian.PutUint16(raw[offHP:], 20)
	binary.LittleEndian.PutUint16(raw[offDFP:], 10)
	binary.LittleEndian.PutUint16(raw[offATA:], 70)
	binary.LittleEndian.PutUint16(raw[offLCK:], 10)
	binary.LittleEndian.PutUint32(raw[offLevel:], level-1)
	binary.LittleEndian.PutUint32(raw[offMeseta:], meseta)
	copy(raw[offName:offName+0x10], FixedText(name, 0x10))
	binary.LittleEndian.PutUint32(raw[offNameColor:], 0xFFFFFFFF)
	raw[offSectionID] = sectionID
	raw[offClass] = class
	// A varied but plausible look, derived from the name so it's stable.
	h := uint32(2166136261)
	for i := 0; i < len(name); i++ {
		h = (h ^ uint32(name[i])) * 16777619
	}
	sh := offVisual + 0x10
	binary.LittleEndian.PutUint16(raw[sh+0x28:], uint16(h%9))        // costume
	binary.LittleEndian.PutUint16(raw[sh+0x2A:], uint16(h>>4%3))     // skin
	binary.LittleEndian.PutUint16(raw[sh+0x2C:], uint16(h>>6%5))     // face
	binary.LittleEndian.PutUint16(raw[sh+0x2E:], uint16(h>>9%3))     // head
	binary.LittleEndian.PutUint16(raw[sh+0x30:], uint16(h>>11%7))    // hair
	binary.LittleEndian.PutUint16(raw[sh+0x32:], uint16(h>>13&0xFF)) // hair r, g, b
	binary.LittleEndian.PutUint16(raw[sh+0x34:], uint16(h>>17&0xFF))
	binary.LittleEndian.PutUint16(raw[sh+0x36:], uint16(h>>21&0xFF))
	binary.LittleEndian.PutUint32(raw[offProportionX:], math.Float32bits(float32(h>>24%100)/100))
	binary.LittleEndian.PutUint32(raw[offProportionY:], math.Float32bits(float32(h>>8%100)/100))
	if int(class) < len(ClassLookLimits) {
		// Keep the hashed look to parts the class has, with its class flags.
		c, _ := ParseCharacter(raw)
		SetLook(raw, c.Look)
	}
	return raw
}

// ---------------------------------------------------------------------------
// Lobby join (67 = you joined, 68 = someone joined, 65 = someone joined your
// game). Layout:
//
//	LobbyFlags (0x0C):
//	  u8 client_id, u8 leader_id, u8 disable_udp(=1), u8 lobby_number,
//	  u8 block_number, u8 enable_battle_mode_v1, u8 event, u8 unused, u32 random_seed
//	then N entries of 0x43C bytes:
//	  PlayerLobbyData (0x20): u32 player_tag, u32 guild_card, BE u32 ip, u32 client_id, char name[0x10]
//	  inventory+disp (0x41C)

// LobbyPlayer is what we need to describe a player in join commands.
type LobbyPlayer struct {
	ClientID  int
	GuildCard uint32
	Name      string
	Raw       []byte // 0x41C character block
}

func lobbyData(b *Builder, p LobbyPlayer) {
	b.U32(0x00010000).U32(p.GuildCard).BE32(0x7F000001).U32(uint32(p.ClientID)).Text(p.Name, 0x10)
}

func characterBlock(b *Builder, raw []byte) {
	if len(raw) >= CharacterRawSize {
		b.Bytes(raw[:CharacterRawSize])
	} else {
		b.Bytes(raw).Zero(CharacterRawSize - len(raw))
	}
}

// JoinLobby builds 65/67/68.
func JoinLobby(clientID, leaderID, lobbyNum, blockNum, event byte, players []LobbyPlayer) (byte, []byte) {
	b := &Builder{}
	b.U8(clientID).U8(leaderID).U8(1).U8(lobbyNum).U8(blockNum).U8(1).U8(event).U8(0).U32(0)
	for _, p := range players {
		lobbyData(b, p)
		characterBlock(b, p.Raw)
	}
	return byte(len(players)), b.B
}

// ParseJoinLobby decodes 65/67/68 for the mock client.
func ParseJoinLobby(p []byte) (clientID, leaderID, lobbyNum byte, players []LobbyPlayer) {
	if len(p) < 0x0C {
		return
	}
	clientID, leaderID, lobbyNum = p[0], p[1], p[3]
	for off := 0x0C; off+0x20+CharacterRawSize <= len(p); off += 0x20 + CharacterRawSize {
		players = append(players, LobbyPlayer{
			GuildCard: U32At(p, off+4), ClientID: int(U32At(p, off+12)),
			Name: CleanName([]byte(TextAt(p, off+16, 0x10))),
			Raw:  append([]byte(nil), p[off+0x20:off+0x20+CharacterRawSize]...),
		})
	}
	return
}

// LeaveLobby builds 66/69: client_id, leader_id, disable_udp, unused.
func LeaveLobby(clientID, leaderID byte) []byte {
	return []byte{clientID, leaderID, 1, 0}
}

// Variations is the 64 command's map choice for each floor: {layout,
// entities}. Layout picks the geometry (MAP_CAVE01_<layout>), entities the
// enemy/object set (..._<layout>_<entities>E.DAT). All zero is always valid.
type Variations [16][2]uint32

// JoinGame builds 64 for DCv2 (0x10C bytes):
//
//	0x000 variations (16 x {u32 layout, u32 entities})
//	0x080 lobby data x4 (by slot)
//	0x100 u8 client_id, leader_id, disable_udp, difficulty, battle_mode, event, section_id, challenge_mode
//	0x108 u32 random_seed
func JoinGame(clientID, leaderID, difficulty, sectionID byte, seed uint32, vars Variations, slots [4]*LobbyPlayer) (byte, []byte) {
	b := &Builder{}
	for _, v := range vars {
		b.U32(v[0]).U32(v[1])
	}
	n := 0
	for _, p := range slots {
		if p == nil {
			b.Zero(0x20)
			continue
		}
		n++
		lobbyData(b, *p)
	}
	b.U8(clientID).U8(leaderID).U8(1).U8(difficulty).U8(0).U8(0).U8(sectionID).U8(0).U32(seed)
	return byte(n), b.B
}

// CreateGame is C1 (C->S), 0x2C bytes: u32 menu_id, u32 item_id, name[0x10],
// password[0x10], u8 difficulty, u8 battle, u8 challenge, u8 episode/v2-only.
type CreateGame struct {
	Name, Password string
	Difficulty     byte
	Battle         bool
	Challenge      bool
}

func ParseCreateGame(p []byte) CreateGame {
	g := CreateGame{Name: CleanName([]byte(TextAt(p, 8, 0x10))), Password: TextAt(p, 0x18, 0x10)}
	if len(p) >= 0x2B {
		g.Difficulty, g.Battle, g.Challenge = p[0x28], p[0x29] != 0, p[0x2A] != 0
	}
	return g
}

func BuildCreateGame(name, password string, difficulty byte) []byte {
	b := &Builder{}
	b.U32(0).U32(0).Text(name, 0x10).Text(password, 0x10).U8(difficulty).U8(0).U8(0).U8(1)
	return b.B
}

// ---------------------------------------------------------------------------
// Quests. A2 (S->C) entries are 0x98 bytes: u32 menu_id, u32 item_id,
// name[0x20], short_description[0x70]. header.flag = count.

type QuestMenuEntry struct {
	MenuID, ItemID uint32
	Name, Short    string
}

func QuestMenu(entries []QuestMenuEntry) (byte, []byte) {
	b := &Builder{}
	for _, e := range entries {
		b.U32(e.MenuID).U32(e.ItemID).Text(AddColor(e.Name), 0x20).Text(AddColor(e.Short), 0x70)
	}
	return byte(len(entries)), b.B
}

func ParseQuestMenu(p []byte) (out []QuestMenuEntry) {
	for off := 0; off+0x98 <= len(p); off += 0x98 {
		out = append(out, QuestMenuEntry{
			MenuID: U32At(p, off), ItemID: U32At(p, off+4),
			Name: StripColor(TextAt(p, off+8, 0x20)), Short: StripColor(TextAt(p, off+0x28, 0x70)),
		})
	}
	return
}

// OpenFile is 44 (S->C) on DC, 0x38 bytes: name[0x22] ("PSO/..."), u8 type,
// filename[0x11], u32 file_size.
func OpenFile(displayName, filename string, size int) []byte {
	b := &Builder{}
	b.Text("PSO/"+displayName, 0x22).U8(0).Text(filename, 0x11).U32(uint32(size))
	return b.B
}

func ParseOpenFile(p []byte) (filename string, size int) {
	return TextAt(p, 0x23, 0x11), int(U32At(p, 0x34))
}

// WriteFileChunk is 13 (S->C), 0x414 bytes: filename[0x10], data[0x400],
// u32 data_size. header.flag = chunk index.
func WriteFileChunk(filename string, chunk []byte) []byte {
	b := &Builder{}
	b.Text(filename, 0x10)
	b.Bytes(chunk).Zero(0x400 - len(chunk)).U32(uint32(len(chunk)))
	return b.B
}

func ParseWriteFileChunk(p []byte) (filename string, data []byte) {
	if len(p) < 0x414 {
		return "", nil
	}
	n := int(U32At(p, 0x410))
	if n > 0x400 {
		n = 0x400
	}
	return TextAt(p, 0, 0x10), p[0x10 : 0x10+n]
}

// ---------------------------------------------------------------------------
// Guild card (sent as subcommand 6x06 inside a 62). DC layout, 0x84 bytes:
//
//	0x00 subcommand header (06 21 00 00)
//	0x04 u32 player_tag, u32 guild_card_number, name[0x18], description[0x48],
//	     unused[0x11], u8 present, u8 language, u8 section_id, u8 char_class
type GuildCard struct {
	GuildCard   uint32
	Name        string
	Description string
	SectionID   byte
	Class       byte
}

func ParseGuildCard(sub []byte) (GuildCard, bool) {
	if len(sub) < 0x81 {
		return GuildCard{}, false
	}
	b := sub[4:]
	return GuildCard{
		GuildCard:   U32At(b, 4),
		Name:        CleanName([]byte(TextAt(b, 8, 0x18))),
		Description: StripColor(TextAt(b, 0x20, 0x48)),
		SectionID:   b[0x7B],
		Class:       b[0x7C],
	}, true
}

func BuildGuildCardSub(gc GuildCard) []byte {
	b := &Builder{}
	b.U8(SubSendGuildCard).U8(0x84 / 4).U16(0)
	b.U32(0x00010000).U32(gc.GuildCard).Text(gc.Name, 0x18).Text(gc.Description, 0x48)
	b.Zero(0x11).U8(1).U8(1).U8(gc.SectionID).U8(gc.Class).Zero(3)
	return b.B
}

// U64BEAt reads a big-endian u64 (hardware IDs), or 0 past the end.
func U64BEAt(p []byte, off int) uint64 {
	if off+8 > len(p) {
		return 0
	}
	return binary.BigEndian.Uint64(p[off:])
}

func clamp01(f float32) float32 {
	if f != f || f < 0 {
		return 0
	}
	if f > 1 {
		return 1
	}
	return f
}
