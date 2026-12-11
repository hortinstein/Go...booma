package avatar

// class describes how one character class's parts are put together: the
// model letter in PL<letter>BDY00.NJ / PL<letter>TEX.AFS, and which archive
// textures each part's texture slots use for the default look. Indices are
// the file layout as documented by community viewers (gitlab.com/dashgl/psov2).
type class struct {
	Name    string
	Letter  byte
	Body    []int
	Head    []int
	Hair    []int // nil: no hair model (androids)
	Cap     []int // nil: no cap model
	Android bool
}

// The last 11 textures of every PL?TEX.AFS are the ten section ID emblems
// (Viridia first) and a blank disc; body texture slot 0 is the emblem.
func emblem(afsLen, section int) int { return afsLen - 11 + section }

// Bone the head, hair and cap hang from.
const headBone = 59

var classes = []class{
	{Name: "HUmar", Letter: 'A', Body: []int{86, 0, 1, 2, 77}, Head: []int{27, 28}, Hair: []int{67, 68}},
	{Name: "HUnewearl", Letter: 'B', Body: []int{176, 76, 77, 75, 78, 163, 172, 0}, Head: []int{121, 125}, Hair: []int{142, 143}},
	{Name: "HUcast", Letter: 'C', Body: []int{101, 0, 1, 2, 90}, Head: []int{3, 4}, Android: true},
	{Name: "RAmar", Letter: 'D', Body: []int{123, 4, 5, 6, 111}, Head: []int{63, 64}, Hair: []int{103, 104, 105}, Cap: []int{2, 3}},
	{Name: "RAcast", Letter: 'E', Body: []int{113, 1, 2, 3, 99, 0}, Head: []int{4}, Android: true},
	{Name: "RAcaseal", Letter: 'F', Body: []int{141, 0, 1, 2, 126}, Head: []int{3, 4}, Android: true},
	{Name: "FOmarl", Letter: 'G', Body: []int{185, 1, 2, 176}, Head: []int{144}, Hair: []int{164}, Cap: []int{3, 4, 5}},
	{Name: "FOnewm", Letter: 'H', Body: []int{178, 4, 5, 166, 0}, Head: []int{135, 139}, Hair: []int{160}, Cap: []int{159, 7, 6}},
	{Name: "FOnewearl", Letter: 'I', Body: []int{279, 1, 2, 267, 0}, Head: []int{238, 234}, Hair: []int{258}, Cap: []int{12, 12, 13}},
}

func classByName(n string) *class {
	for i := range classes {
		if classes[i].Name == n {
			return &classes[i]
		}
	}
	return nil
}
