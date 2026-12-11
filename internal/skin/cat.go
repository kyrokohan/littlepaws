package skin

// The cat is orange with a white muzzle and paws: side-on, its head turned to you, its tail up.
// A line is a half row, so the art looks twice as tall here as on screen.
var catPalette = palette{
	'o': 215, // coat
	'd': 173, // stripes, tail tip, closed eyes
	'w': 255, // muzzle, paws
	'k': 16,  // eyes
	'p': 211, // nose
}

// Cat is the first cat: 10 columns by 3 rows, its feet the middle 4 columns.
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

// Cat4 is a draft of the cat 4 rows tall, to compare with Cat: the size not picked is deleted.
var Cat4 = build(10, 8, 3, 7, catPalette, [NumPoses][]string{
	Idle: {cat4Idle},
	Walk: {cat4Idle, cat4Step},
	Sit: {`
		.....o...o
		.....ooooo
		.....okoko
		.....okoko
		....oowpwo
		...ooooooo
		..ooooooo.
		.doooow.w.`},
	Sleep: {`
		..........
		..........
		..........
		..........
		....o...o.
		..ooooooo.
		..ooododo.
		..doowpwo.`},
})

const (
	cat4Idle = `
		.....o...o
		.....ooooo
		d....okoko
		o....okoko
		.oodoowpwo
		.ooooooooo
		..ooooooo.
		...w..w...`
	cat4Step = `
		.....o...o
		.....ooooo
		.....okoko
		d....okoko
		ooodoowpwo
		.ooooooooo
		..ooooooo.
		....ww....`
)
