package subscription

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"errors"
	"fmt"
	mrand "math/rand/v2"
	"regexp"
	"slices"
	"strings"

	"hermes/internal/i18n"
)

// What a panel is told about the device: x-hwid, to tell a user's devices
// apart, and x-device-model, the name its list shows. Nothing is read from
// the hardware.

// NewDeviceID is the x-hwid of this installation: random (Remnawave wants
// 10–64 Latin letters, digits, "=" or "-").
func NewDeviceID() string { return rand.Text() }

// OwnDeviceID is the x-hwid of one subscription, when each has its own: made
// from a secret no panel is sent, so two panels can't tell it's one device,
// and from the link, so adding it again isn't one more device.
func OwnDeviceID(secret, link string) string {
	h := hmac.New(sha256.New, []byte(secret))
	h.Write([]byte(strings.TrimSpace(link)))
	return base32.StdEncoding.EncodeToString(h.Sum(nil))[:26]
}

var deviceID = regexp.MustCompile(`^[a-zA-Z0-9=-]{10,64}$`)

// Device is the ID in a settings file. It returns only to the same system,
// so that a phone's file loaded on a PC doesn't make the two one device.
type Device struct {
	OS string `json:"os"` // "windows" or "android"
	ID string `json:"id"`
	// Secret: for OwnDeviceID; "" when none was needed
	Secret string `json:"secret,omitempty"`
}

// For tells whether a file's device may be taken over on this system.
func (d *Device) For(os string) bool { return d != nil && d.OS == os && deviceID.MatchString(d.ID) }

var (
	deviceWords = strings.Fields(`Agile Amber Arctic Azure Bold Brave Bright Bronze Calm Clever Copper Coral
		Cosmic Crimson Crystal Curious Gentle Golden Happy Hidden Indigo Ivory Jade Keen Lucky Lunar Mellow
		Misty Noble Polar Quick Quiet Scarlet Silent Silver Solar Swift Velvet Vivid Wild`)
	deviceColors = strings.Fields(`amber azure black blue bronze copper coral crimson cyan gold green gray
		indigo ivory jade lime navy olive orange pearl pink plum purple red ruby silver teal violet white yellow`)
	deviceThings = strings.Fields(`anchor apollo arrow atlas aurora autumn beacon breeze cactus canyon castle
		cedar cloud comet compass cookie cosmos crater delta desert dragon echo eclipse ember feather
		fjord forest galaxy garden glacier granite harbor harvest hazel helios horizon island jasmine jungle
		kite lagoon lantern lemon lotus magnet mango maple marble meadow meteor mint mirage mosaic nebula
		nectar nova oasis ocean olympus orbit orchid orion pebble pepper phoenix pixel planet prairie prism
		pumpkin quartz rain raven ridge river rocket saffron sail saturn shadow sierra snow spark spruce
		storm summit sunset thunder tiger titan tornado tulip tundra valley vertex violin volcano voyage
		walnut waterfall wave willow winter zenith zephyr`)
	deviceAnimals = strings.Fields(`Badger Bear Beaver Bison Capybara Cat Cheetah Corgi Crane Deer Dolphin
		Falcon Fox Gecko Hamster Hedgehog Heron Husky Koala Lemur Lynx Marmot Moose Narwhal Octopus Orca
		Otter Owl Panda Pelican Penguin Puffin Quokka Rabbit Raccoon Seal Sloth Squirrel Turtle Wolf`)
)

// DeviceName is the made-up name of a device, "Amber Fox" or "river-54":
// always the same for its ID.
func DeviceName(id string) string {
	if id == "" {
		return ""
	}
	h := sha256.Sum256([]byte(id))
	n := func(i, of int) int { return (int(h[i])<<8 | int(h[i+1])) % of }
	return makeName(h[6]%2 == 1, n)
}

// NewDeviceName is another made-up name than old, of the kind the user
// picks: "Amber Fox" (two words) or "river-54".
func NewDeviceName(twoWords bool, old string) string {
	for {
		if n := makeName(twoWords, func(_, of int) int { return mrand.IntN(of) }); n != old {
			return n
		}
	}
}

// makeName puts a name together; n picks one of so many, from 2 bytes at i.
func makeName(twoWords bool, n func(i, of int) int) string {
	if !twoWords {
		words := slices.Concat(deviceColors, deviceThings, strings.Fields(strings.ToLower(strings.Join(deviceAnimals, " "))))
		return fmt.Sprintf("%s-%d", words[n(0, len(words))], 10+n(4, 90))
	}
	return deviceWords[n(0, len(deviceWords))] + " " + deviceAnimals[n(2, len(deviceAnimals))]
}

// CheckDeviceModel trims a name the user gave: it goes into a header, so
// Latin letters, digits and signs only.
func CheckDeviceModel(name string) (string, error) {
	name = strings.TrimSpace(name)
	bad := strings.ContainsFunc(name, func(r rune) bool { return r < ' ' || r > '~' })
	if bad || len(name) > 64 {
		return "", errors.New(i18n.T("the device name: up to 64 Latin letters, digits and signs",
			"имя устройства: до 64 символов, только латиница, цифры и знаки"))
	}
	return name, nil
}

// OwnID is the ID a subscription from a file (saved with own) keeps: the
// same on the same system, another one made with secret elsewhere.
func (d *Device) OwnID(os, own, secret, link string) string {
	if own == "" || d.For(os) && deviceID.MatchString(own) {
		return own
	}
	return OwnDeviceID(secret, link)
}

// Device is what goes to the panel for an ID: "" and "" when turned off.
// own is the subscription's own ID, if it has one; the name goes with it, as
// the same one everywhere would tell the device.
func (s Settings) Device(id, own string) (hwid, model string) {
	if s.HideDevice {
		return "", ""
	}
	if own != "" {
		return own, DeviceName(own)
	}
	if id == "" {
		return "", ""
	}
	return id, cmpOr(s.DeviceModel, DeviceName(id))
}
