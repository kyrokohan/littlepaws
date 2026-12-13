package skin

// Coat is a cat's colour: another palette over the same art.
type Coat uint8

const (
	Orange Coat = iota // the default
	Black
	Grey
	White
	NumCoats
)

// coats colour the cat's art: side-on, its head turned to you, its tail up, with a white muzzle
// and paws. Every nose is the same pink, which the heart over a petted cat matches.
var coats = [NumCoats]palette{
	//      coat      stripes, tail tip, closed eyes; muzzle, paws; eyes;  nose
	Orange: {'o': 215, 'd': 173, 'w': 255, 'k': 16, 'p': 211},
	Black:  {'o': 238, 'd': 244, 'w': 255, 'k': 220, 'p': 211}, // charcoal, or it vanishes on a dark theme
	Grey:   {'o': 248, 'd': 240, 'w': 255, 'k': 16, 'p': 211},
	White:  {'o': 255, 'd': 248, 'w': 255, 'k': 16, 'p': 211},
}

// Cats are the cats by coat, then 3 rows tall (10 columns, its feet the middle 4) and 4 rows tall
// (12 columns, its feet the middle 4).
var Cats = func() (c [NumCoats][2]*Skin) {
	for coat, pal := range coats {
		c[coat] = [2]*Skin{build(10, 6, 3, 7, pal, catArt), build(12, 8, 4, 8, pal, cat4Art)}
	}
	return c
}()

// Cat and Cat4 are the orange cats, 3 rows tall (the default) and 4.
var (
	Cat  = Cats[Orange][0]
	Cat4 = Cats[Orange][1]
)

// catArt is the cat 3 rows tall. A line is a half row, so the art looks twice as tall here as on
// screen.
var catArt = [NumPoses][]string{
	Idle: {catIdle},
	Walk: {catIdle, catStep},
	Jump: {`
		.....o...o
		.....ooooo
		do...okoko
		.oodoowpwo
		..oooooow.
		.w........`},
	Fall: {`
		d....o...o
		o....ooooo
		o....okoko
		.oodoowpwo
		.oooooooo.
		.w.w..w.w.`},
	Land: {`
		..........
		.....o...o
		.....ooooo
		d....okoko
		.oodoowpwo
		.owoooowo.`},
	Sit: {`
		.....o...o
		.....ooooo
		.....okoko
		....oowpwo
		...oooooo.
		.doooow.w.`},
	Sleep: {`
		..........
		..........
		....o...o.
		..ooooooo.
		..ooododo.
		..doowpwo.`},
	Startled: {`
		d....o...o
		d.oo.ooooo
		doooookoko
		.ooooowpwo
		...o..o...
		...w..w...`},
}

const (
	catIdle = `
		.....o...o
		d....ooooo
		o....okoko
		.oodoowpwo
		..ooooooo.
		...w..w...`
	catStep = `
		.....o...o
		.....ooooo
		d....okoko
		ooodoowpwo
		..ooooooo.
		....ww....`
)

// cat4Art is the cat 4 rows tall, drawn as catArt is.
var cat4Art = [NumPoses][]string{
	Idle: {cat4Idle},
	Walk: {cat4Idle, cat4Step},
	Jump: {`
		.....o.....o
		.....oo...oo
		.....ooooooo
		do...ookokoo
		.oodooowpwoo
		..ooooooooow
		.oooooooooo.
		.w..........`},
	Fall: {`
		d....o.....o
		o....oo...oo
		o....ooooooo
		o....ookokoo
		.oodooowpwoo
		.oooooooooo.
		.oooooooooo.
		.w.w....w.w.`},
	Land: {`
		............
		.....o.....o
		.....oo...oo
		.....ooooooo
		d....ookokoo
		.oodooowpwoo
		.oooooooooo.
		.owwoooowwo.`},
	Sit: {`
		.....o.....o
		.....oo...oo
		.....ooooooo
		.....ookokoo
		....ooowpwoo
		...oooooooo.
		..ooooooooo.
		.dooooow.w..`},
	Sleep: {`
		............
		............
		............
		....o.....o.
		....oo...oo.
		..ooooooooo.
		..oooododoo.
		.ddooowpwoo.`},
	Startled: {`
		d....o.....o
		d....oo...oo
		d.oo.ooooooo
		dooooookokoo
		.oooooowpwoo
		..oooooooo..
		...o.o..o.o.
		...w.w..w.w.`},
}

const (
	cat4Idle = `
		.....o.....o
		.....oo...oo
		d....ooooooo
		o....ookokoo
		.oodooowpwoo
		..ooooooooo.
		..ooooooooo.
		...ww...ww..`
	cat4Step = `
		.....o.....o
		.....oo...oo
		.....ooooooo
		d....ookokoo
		ooodooowpwoo
		..ooooooooo.
		..ooooooooo.
		....ww.ww...`
)
