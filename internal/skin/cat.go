package skin

// Coat is a cat's colour: another palette over the same art.
type Coat uint8

const (
	Orange Coat = iota // the default
	Black
	Grey
	White
	Calico // white, with patches of orange, black and grey, and brown stripes
	NumCoats
)

// nose is every cat's nose: the pink the heart over a petted cat matches.
const nose = 211

// solid is a coat of one colour: the calico's patches, 'a', 'b' and 'g' in the art, are the coat
// too, so a solid cat shows none.
func solid(coat, stripes, closed, muzzle, eyes uint8) palette {
	return palette{'o': coat, 'a': coat, 'b': coat, 'g': coat, 'd': stripes, 'c': closed, 'w': muzzle, 'k': eyes, 'p': nose}
}

// coats colour the cat's art: side-on, its head turned to you, its tail up.
var coats = [NumCoats]palette{
	//            coat stripes and tail tip; closed eyes; muzzle and paws; eyes
	Orange: solid(215, 173, 173, 255, 16),
	Black:  solid(16, 16, 238, 16, 178), // all black, closed eyes charcoal; golden eyes, as a brighter yellow glows bigger on black
	Grey:   solid(248, 240, 240, 255, 16),
	White:  solid(255, 248, 248, 255, 16),
	Calico: {'o': 255, 'a': 208, 'b': 238, 'g': 245, 'd': 94, 'c': 94, 'w': 255, 'k': 16, 'p': nose},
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
// screen. 'o' is the coat; 'a', 'b' and 'g' are where the calico has its patches; 'c' is closed eyes.
var catArt = [NumPoses][]string{
	Idle: {catIdle},
	Walk: {catIdle, catStep},
	Jump: {`
		.....a...b
		.....aaobb
		dg...akokb
		.bbdoowpwo
		..aaoooow.
		.w........`},
	Fall: {`
		d....a...b
		g....aaobb
		g....akokb
		.bbdoowpwo
		.aaaooooo.
		.w.w..w.w.`},
	Land: {`
		..........
		.....a...b
		.....aaobb
		d....akokb
		.bbdoowpwo
		.awoooowo.`},
	Sit: {`
		.....a...b
		.....aaobb
		.....akokb
		....bowpwo
		...baaooo.
		.dgaaow.w.`},
	Sleep: {`
		..........
		..........
		....a...b.
		..bbaaobb.
		..gaacocb.
		..dgowpwo.`},
	Startled: {`
		d....a...b
		d.bb.aaobb
		dgbbaakokb
		.aaooowpwo
		...o..o...
		...w..w...`},
}

const (
	catIdle = `
		.....a...b
		d....aaobb
		g....akokb
		.bbdoowpwo
		..aaooooo.
		...w..w...`
	catStep = `
		.....a...b
		.....aaobb
		d....akokb
		gbbdoowpwo
		..aaooooo.
		....ww....`
)

// cat4Art is the cat 4 rows tall, drawn as catArt is.
var cat4Art = [NumPoses][]string{
	Idle: {cat4Idle},
	Walk: {cat4Idle, cat4Step},
	Jump: {`
		.....a.....b
		.....aa...bb
		.....aaaobbb
		dg...aakokbb
		.bbdoaowpwob
		..aaaoooooow
		.aaoooooooo.
		.w..........`},
	Fall: {`
		d....a.....b
		g....aa...bb
		g....aaaobbb
		g....aakokbb
		.bbdoaowpwob
		.aaaooooooo.
		.aaoooooooo.
		.w.w....w.w.`},
	Land: {`
		............
		.....a.....b
		.....aa...bb
		.....aaaobbb
		d....aakokbb
		.bbdoaowpwob
		.aaaooooooo.
		.awwoooowwo.`},
	Sit: {`
		.....a.....b
		.....aa...bb
		.....aaaobbb
		.....aakokbb
		....baowpwob
		...bbaaoooo.
		..baaaooooo.
		.dgaaoow.w..`},
	Sleep: {`
		............
		............
		............
		....a.....b.
		....aa...bb.
		..bbaaaobbb.
		..ggaacocbb.
		.ddgoowpwob.`},
	Startled: {`
		d....a.....b
		d....aa...bb
		d.bb.aaaobbb
		dgbboaakokbb
		.aaoooowpwob
		..aaoooooo..
		...o.o..o.o.
		...w.w..w.w.`},
}

const (
	cat4Idle = `
		.....a.....b
		.....aa...bb
		d....aaaobbb
		g....aakokbb
		.bbdoaowpwob
		..aaaoooooo.
		..aaooooooo.
		...ww...ww..`
	cat4Step = `
		.....a.....b
		.....aa...bb
		.....aaaobbb
		d....aakokbb
		gbbdoaowpwob
		..aaaoooooo.
		..aaooooooo.
		....ww.ww...`
)
