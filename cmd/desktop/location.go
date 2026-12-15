package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

type location string

const (
	locationLocal location = "local"
	locationCloud location = "cloud"
)

const locationFile = "location.json"

func (l location) valid() bool { return l == locationLocal || l == locationCloud }

// loadLocation reads the saved choice; a missing, corrupt or unknown value is
// "not saved", never an error, so a damaged file only re-asks the question.
func loadLocation(dir string) (location, bool, error) {
	data, err := os.ReadFile(filepath.Join(dir, locationFile))
	if errors.Is(err, os.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	var v struct {
		Location location `json:"location"`
	}
	if json.Unmarshal(data, &v) != nil || !v.Location.valid() {
		return "", false, nil
	}
	return v.Location, true, nil
}

func saveLocation(dir string, l location) error {
	if !l.valid() {
		return errors.New("unknown location")
	}
	data, err := json.Marshal(struct {
		Location location `json:"location"`
	}{l})
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, locationFile+".*.tmp")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if err := errors.Join(werr, cerr); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), filepath.Join(dir, locationFile)); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return nil
}

// startupLocation: a saved choice wins; otherwise an existing database means
// an install that predates the choice, which was always local.
func startupLocation(dir string) (loc location, choose bool) {
	if l, ok, err := loadLocation(dir); err == nil && ok {
		return l, false
	}
	if _, err := os.Stat(filepath.Join(dir, "econumo.sqlite")); err == nil {
		return locationLocal, false
	}
	return "", true
}
