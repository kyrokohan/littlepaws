package skin

// The cat is orange with a white muzzle and paws: side-on, its head turned to you, its tail up.
// A line is a half row, so the art looks twice as tall here as on screen.
var catPalette = palette{
	'o': 215, // coat
	'd': 173, // stripes, tail tip, closed eyes
	'w': 255, // muzzle, paws (3 rows), eye shine (5 rows)
	'k': 16,  // eyes
	'p': 211, // nose
	'c': 230, // muzzle, chest, paws (5 rows)
	'e': 217, // inside the ears, cheeks (5 rows)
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

// Cat5 is a draft of the cat 5 rows tall, with more to its face, to compare with Cat: the size
// not picked is deleted.
var Cat5 = build(14, 10, 4, 10, catPalette, [NumPoses][]string{
	Idle: {cat5Idle},
	Walk: {cat5Idle, cat5Step},
	Jump: {`
		......o......o
		......oe....eo
		......oooddooo
		dd....okwookwo
		.oo...okkookko
		..ododoeoppoeo
		..oooooocccco.
		..oooooocccoo.
		.cooooooooooc.
		cc..........cc`},
	Fall: {`
		d.....o......o
		o.....oe....eo
		o.....oooddooo
		o.....okwookwo
		.o....okkookko
		..ododoeoppoeo
		..oooooocccco.
		..oooooocccoo.
		.oooooooooooo.
		.c.c......c.c.`},
	Land: {`
		..............
		......o......o
		......oe....eo
		......oooddooo
		d.....okwookwo
		.o....okkookko
		.ooddooeoppoeo
		.ooooooocccco.
		.ooooooocccooo
		ccoooooooooocc`},
	Sit: {`
		......o......o
		......oe....eo
		......oooddooo
		......okwookwo
		.....ookkookko
		...ooooeoppoeo
		..oooooocccco.
		.ooooooocccoo.
		.ooooooocccoo.
		ddooooocc.cc..`},
	Sleep: {`
		..............
		..............
		..............
		..............
		......o......o
		......oe....eo
		..oooooooddooo
		.oododokkookko
		.ooooooeoppoeo
		dddoooocccccco`},
	Startled: {`
		dd....o......o
		od....oe....eo
		oo....oooddooo
		.o.oo.okwookwo
		.ooooookkookko
		..oddooeoppoeo
		..oooooocccco.
		..oo..oocco...
		..o..o..o..o..
		..c..c..c..c..`},
})

const (
	cat5Idle = `
		......o......o
		......oe....eo
		d.....oooddooo
		o.....okwookwo
		.o....okkookko
		..ododoeoppoeo
		..oooooocccco.
		..oooooocccoo.
		..ooooooooooo.
		..cc.cc..cc...`
	cat5Step = `
		......o......o
		.d....oe....eo
		o.....oooddooo
		o.....okwookwo
		.o....okkookko
		..ododoeoppoeo
		..oooooocccco.
		..oooooocccoo.
		..ooooooooooo.
		...cc.cc.cc...`
)
