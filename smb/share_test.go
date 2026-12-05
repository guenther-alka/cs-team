package smb

import "testing"

func TestShareTable(t *testing.T) {
	const (
		gRead  = 0x80000000
		gWrite = 0x40000000
		rw     = gRead | gWrite
		attr   = 0x00100080 // READ_ATTRIBUTES | SYNCHRONIZE
	)
	st := &shareTable{m: map[*openFile]*shareEnt{}}
	a, b, c, d := &openFile{}, &openFile{}, &openFile{}, &openFile{}

	// Office-Muster: erstes Oeffnen RW mit SHARE_READ, zweites RW muss scheitern, Lesen klappt
	if !st.add(a, "/s/x.docx", rw, shareRead) {
		t.Fatal("erstes Oeffnen abgelehnt")
	}
	if st.add(b, "/s/x.docx", rw, shareRead|shareWrite) {
		t.Fatal("zweites Schreiben erlaubt")
	}
	if !st.add(b, "/s/x.docx", gRead, shareRead|shareWrite) {
		t.Fatal("Lesen neben SHARE_READ abgelehnt")
	}
	// neues Oeffnen ohne SHARE_WRITE scheitert, weil a schreibt
	if st.add(c, "/s/x.docx", gRead, shareRead) {
		t.Fatal("Lesen ohne SHARE_WRITE neben Schreiber erlaubt")
	}
	// Attribut-Zugriff kollidiert nie, auch mit share 0
	if !st.add(c, "/s/x.docx", attr, 0) {
		t.Fatal("Attributzugriff abgelehnt")
	}
	// ... und blockiert spaeter auch niemanden
	st.release(a)
	st.release(b)
	if !st.add(d, "/s/x.docx", rw, 0) {
		t.Fatal("Attribut-Handle blockiert exklusives Oeffnen")
	}
	// andere Datei unabhaengig
	if !st.add(a, "/s/y.txt", rw, 0) {
		t.Fatal("andere Datei blockiert")
	}
	// Loeschen ohne SHARE_DELETE
	if st.add(b, "/s/y.txt", 0x00010000, shareRead|shareWrite|shareDelete) {
		t.Fatal("DELETE ohne SHARE_DELETE erlaubt")
	}
	// Rename: Eintrag folgt dem Handle
	st.rename(a, "/s/z.txt")
	if !st.add(b, "/s/y.txt", rw, 0) {
		t.Fatal("alter Pfad nach Rename noch belegt")
	}
	if st.add(c, "/s/z.txt", gRead, 7) {
		t.Fatal("neuer Pfad nach Rename frei")
	}
	if accessClass(0x02000000) != accRead|accWrite|accDelete || accessClass(attr) != 0 {
		t.Fatal("accessClass")
	}
}
