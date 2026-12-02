package artifacts

import "testing"

func TestFileOwnershipAndContent(t *testing.T) {
	a, b := new(Set), new(Set)
	f, e := Output("values.csv", []byte("n,value\n1,2\n"))
	if e != nil {
		t.Fatal(e)
	}
	h, e := a.Put(f)
	if e != nil {
		t.Fatal(e)
	}
	if _, ok := b.Get(h); ok {
		t.Fatal("leaked handle")
	}
	for _, n := range []string{"bad.html", "../data.txt", "x.png"} {
		if _, e := Output(n, []byte("<html>bad</html>")); e == nil {
			t.Fatal(n)
		}
	}
}
