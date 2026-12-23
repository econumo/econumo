package ebridge

import "time"

func (d *Directory) SetWait(w time.Duration) { d.wait = w }
