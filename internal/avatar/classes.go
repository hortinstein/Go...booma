package avatar

// tex picks an archive texture for one model texture slot:
// Base + costume*Costume + skin*Skin + face*Face. Most slots are fixed.
type tex struct{ Base, Costume, Skin, Face int }

func (t tex) index(l variant) int {
	return t.Base + l.costume*t.Costume + l.skin*t.Skin + l.face*t.Face
}

// variant is the appearance clamped to what a class has mapped.
type variant struct{ costume, skin, face int }

func fixed(ix ...int) []tex {
	out := make([]tex, len(ix))
	for i, n := range ix {
		out[i] = tex{Base: n}
	}
	return out
}

// class describes how one character class's parts are put together: the
// model letter in PL<letter>BDY00.NJ / PL<letter>TEX.AFS and which archive
// texture fills each texture slot of each part.
//
// Default slots follow the layout documented by community viewers
// (gitlab.com/dashgl/psov2, built from the PC archives). Costume and skin
// formulas, and corrections for the Dreamcast archives, were checked against
// the real client (FOnewearl costume 4 / skin 1, HUmar costume 0); the other
// classes keep their default costume until checked the same way.
type class struct {
	Name     string
	Letter   byte
	Costumes int // counts, for clamping; 0 = not mapped (default only)
	Skins    int
	Faces    int
	Body     []tex // slot 0 is the section ID emblem (see emblem)
	Head     []tex
	Hair     []tex // nil: no hair model (androids)
	Cap      []tex // nil: no cap model
	Android  bool
}

// Bone the head, hair and cap hang from.
const headBone = 59

var classes = []class{
	{Name: "HUmar", Letter: 'A', Costumes: 9,
		Body: []tex{{Base: 86}, {0, 3, 0, 0}, {1, 3, 0, 0}, {2, 3, 0, 0}, {77, 1, 0, 0}}, Head: fixed(27, 28), Hair: fixed(67, 68)},
	{Name: "HUnewearl", Letter: 'B', Body: fixed(176, 76, 77, 75, 78, 163, 172, 0), Head: fixed(121, 125), Hair: fixed(142, 143)},
	{Name: "HUcast", Letter: 'C', Body: fixed(101, 0, 1, 2, 90), Head: fixed(3, 4), Android: true},
	{Name: "RAmar", Letter: 'D', Body: fixed(123, 4, 5, 6, 111), Head: fixed(63, 64), Hair: fixed(103, 104, 105), Cap: fixed(2, 3)},
	{Name: "RAcast", Letter: 'E', Body: fixed(113, 1, 2, 3, 99, 0), Head: fixed(4), Android: true},
	{Name: "RAcaseal", Letter: 'F', Body: fixed(141, 0, 1, 2, 126), Head: fixed(3, 4), Android: true},
	{Name: "FOmarl", Letter: 'G', Body: fixed(185, 1, 2, 176), Head: fixed(144), Hair: fixed(164), Cap: fixed(3, 4, 5)},
	{Name: "FOnewm", Letter: 'H', Body: fixed(178, 4, 5, 166, 0), Head: fixed(135, 139), Hair: fixed(160), Cap: fixed(159, 7, 6)},
	// 9 costumes x 26 textures: 4 skins x (torso, skirt, limbs), then
	// gloves (+14) and the cap's puffs (+12) and hat (+13). Ears 234+skin,
	// 5 faces x 4 skins from 238, hair 258.., emblems last.
	{Name: "FOnewearl", Letter: 'I', Costumes: 9, Skins: 4, Faces: 5,
		Body: []tex{{Base: 271}, {0, 26, 3, 0}, {1, 26, 3, 0}, {2, 26, 3, 0}, {14, 26, 0, 0}},
		Head: []tex{{238, 0, 1, 4}, {234, 0, 1, 0}}, Hair: fixed(258), Cap: []tex{{12, 26, 0, 0}, {12, 26, 0, 0}, {13, 26, 0, 0}}},
}

// The last 11 textures of every PL?TEX.AFS are the ten section ID emblems
// (Viridia first) and a blank disc; body texture slot 0 is the emblem.
func emblem(afsLen, section int) int { return afsLen - 11 + section }

func classByName(n string) *class {
	for i := range classes {
		if classes[i].Name == n {
			return &classes[i]
		}
	}
	return nil
}
