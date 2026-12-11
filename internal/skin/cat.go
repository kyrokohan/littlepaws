package skin

// The cat is orange with a white muzzle and paws: side-on, its head turned to you, its tail up.
// A line is a half row, so the art looks twice as tall here as on screen.
var catPalette = palette{
	'o': 215, // coat
	'd': 173, // stripes, tail tip, closed eyes
	'w': 255, // muzzle, paws
	'k': 16,  // eyes
	'p': 211, // nose
	'e': 130, // inside the ears (4 rows)
}

// Cat is the cat 3 rows tall, the default: 10 columns, its feet the middle 4 columns.
var Cat = build(10, 6, 3, 7, catPalette, [NumPoses][]string{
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
})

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

// Cat4 is the cat 4 rows tall, drawn as Cat is, with brown inside its ears.
var Cat4 = build(12, 8, 4, 8, catPalette, [NumPoses][]string{
	Idle: {cat4Idle},
	Walk: {cat4Idle, cat4Step},
	Jump: {`
		.....o.....o
		.....eo...oe
		.....ooooooo
		do...ookokoo
		.oodooowpwoo
		..ooooooooow
		.oooooooooo.
		.w..........`},
	Fall: {`
		d....o.....o
		o....eo...oe
		o....ooooooo
		o....ookokoo
		.oodooowpwoo
		.oooooooooo.
		.oooooooooo.
		.w.w....w.w.`},
	Land: {`
		............
		.....o.....o
		.....eo...oe
		.....ooooooo
		d....ookokoo
		.oodooowpwoo
		.oooooooooo.
		.owwoooowwo.`},
	Sit: {`
		.....o.....o
		.....eo...oe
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
		....eo...oe.
		..ooooooooo.
		..oooododoo.
		.ddooowpwoo.`},
	Startled: {`
		d....o.....o
		d....eo...oe
		d.oo.ooooooo
		dooooookokoo
		.oooooowpwoo
		..oooooooo..
		...o.o..o.o.
		...w.w..w.w.`},
})

const (
	cat4Idle = `
		.....o.....o
		.....eo...oe
		d....ooooooo
		o....ookokoo
		.oodooowpwoo
		..ooooooooo.
		..ooooooooo.
		...ww...ww..`
	cat4Step = `
		.....o.....o
		.....eo...oe
		.....ooooooo
		d....ookokoo
		ooodooowpwoo
		..ooooooooo.
		..ooooooooo.
		....ww.ww...`
)
