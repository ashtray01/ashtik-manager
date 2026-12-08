package devices_test

import (
	"testing"

	"github.com/ashtik/ashtik-manager/internal/devices"
)

func backupInput() devices.Input {
	return devices.Input{Name: "router-1", Host: "192.0.2.10", Port: 22, Username: "admin"}
}

func TestValidateInputBackupFrequency(t *testing.T) {
	freq := "weekly"
	in := backupInput()
	in.BackupFrequency = &freq
	if err := devices.ValidateInput(&in); err != nil {
		t.Fatalf("weekly frequency rejected: %v", err)
	}
	if in.BackupFrequency == nil || *in.BackupFrequency != "weekly" {
		t.Fatalf("frequency = %v, want weekly", in.BackupFrequency)
	}

	bad := "hourly"
	in = backupInput()
	in.BackupFrequency = &bad
	if err := devices.ValidateInput(&in); err == nil {
		t.Fatal("hourly frequency accepted")
	}

	empty := ""
	in = backupInput()
	in.BackupFrequency = &empty
	if err := devices.ValidateInput(&in); err != nil {
		t.Fatalf("inherit frequency rejected: %v", err)
	}
}

func TestValidateInputBackupWeekdayAndMonthday(t *testing.T) {
	weekday := 8
	in := backupInput()
	in.BackupWeekday = &weekday
	if err := devices.ValidateInput(&in); err == nil {
		t.Fatal("weekday 8 accepted")
	}

	monthday := 32
	in = backupInput()
	in.BackupMonthday = &monthday
	if err := devices.ValidateInput(&in); err == nil {
		t.Fatal("monthday 32 accepted")
	}

	weekday = 0
	monthday = 0
	in = backupInput()
	in.BackupWeekday = &weekday
	in.BackupMonthday = &monthday
	if err := devices.ValidateInput(&in); err != nil {
		t.Fatalf("inherit values rejected: %v", err)
	}
}
