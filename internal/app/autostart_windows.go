package app

import (
	"bytes"
	"encoding/xml"
	"os"
	"os/exec"
	"os/user"
	"strings"
	"syscall"
	"unicode/utf16"
)

// Autostart is a Task Scheduler task running at logon with highest
// privileges: the app requires admin rights, and a task started this way
// does not show a UAC prompt (a Run registry key would).
const taskName = "Hermes"

// taskMarker tells tasks made by this version from older ones, which
// schtasks created with its defaults.
const taskMarker = "Hermes autostart v2"

// taskXML describes the task. Unlike the defaults of `schtasks /Create`, it
// has no 72-hour run limit (Windows would end Hermes after three days), no
// battery conditions and normal priority instead of below normal.
func taskXML(exe, userSID string) string {
	return `<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo><Description>` + taskMarker + `</Description></RegistrationInfo>
  <Triggers>
    <LogonTrigger><Enabled>true</Enabled><UserId>` + xmlText(userSID) + `</UserId></LogonTrigger>
  </Triggers>
  <Principals>
    <Principal id="Author">
      <UserId>` + xmlText(userSID) + `</UserId>
      <LogonType>InteractiveToken</LogonType>
      <RunLevel>HighestAvailable</RunLevel>
    </Principal>
  </Principals>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <ExecutionTimeLimit>PT0S</ExecutionTimeLimit>
    <Priority>5</Priority>
  </Settings>
  <Actions Context="Author">
    <Exec><Command>` + xmlText(exe) + `</Command><Arguments>--autostart</Arguments></Exec>
  </Actions>
</Task>
`
}

func xmlText(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func schtasks(args ...string) ([]byte, error) {
	cmd := exec.Command("schtasks.exe", args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
	return cmd.Output()
}

func setAutostart(exe string, enable bool) error {
	if !enable {
		if !autostartEnabled() {
			return nil
		}
		_, err := schtasks("/Delete", "/F", "/TN", taskName)
		return err
	}
	u, err := user.Current()
	if err != nil {
		return err
	}
	// schtasks reads task XML as UTF-16 with a byte order mark
	f, err := os.CreateTemp("", "hermes-task-*.xml")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	units := utf16.Encode([]rune(taskXML(exe, u.Uid)))
	data := make([]byte, 2, 2+2*len(units))
	data[0], data[1] = 0xFF, 0xFE
	for _, c := range units {
		data = append(data, byte(c), byte(c>>8))
	}
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	_, err = schtasks("/Create", "/F", "/TN", taskName, "/XML", f.Name())
	return err
}

func autostartEnabled() bool {
	_, err := schtasks("/Query", "/TN", taskName)
	return err == nil
}

// autostartCurrent: the task starts this exe and was made by this version.
func autostartCurrent(exe string) bool {
	out, err := schtasks("/Query", "/TN", taskName, "/XML")
	if err != nil {
		return false
	}
	x := strings.ToLower(decodeText(out))
	return strings.Contains(x, strings.ToLower(taskMarker)) &&
		strings.Contains(x, strings.ToLower("<command>"+xmlText(exe)+"</command>"))
}

// decodeText reads output that may be UTF-16 (with or without a BOM).
func decodeText(b []byte) string {
	if len(b) >= 2 && (b[0] == 0xFF && b[1] == 0xFE || bytes.Count(b, []byte{0}) > len(b)/4) {
		if b[0] == 0xFF && b[1] == 0xFE {
			b = b[2:]
		}
		u := make([]uint16, len(b)/2)
		for i := range u {
			u[i] = uint16(b[2*i]) | uint16(b[2*i+1])<<8
		}
		return string(utf16.Decode(u))
	}
	return string(b)
}
