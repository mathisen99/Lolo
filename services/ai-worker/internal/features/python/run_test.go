package python

import (
	"context"
	"os"
	"strings"
	"testing"
)

func TestInstalledSandbox(t *testing.T) {
	venv := os.Getenv("LOLO_TEST_VENV")
	if venv == "" {
		t.Skip("set LOLO_TEST_VENV to exercise the installed systemd and bubblewrap sandbox")
	}
	code := `
import os, socket, sys
from sympy import factorial
from scipy.special import expit
import pandas, PIL
assert not os.path.isdir('/home') or not os.listdir('/home')
from PIL import Image
assert Image.new('RGB', (2, 2)).resize((3, 3)).size == (3, 3)
try:
    from PIL import _imagingmath
except ImportError:
    pass
else:
    raise AssertionError('native ImageMath visible in sandbox')
assert not os.path.exists('/run/lolo-fetch.sock')
assert not os.path.exists('/run/user')
assert not os.environ.get('OPENAI_API_KEY')
s = socket.socket()
assert s.connect_ex(('1.1.1.1',443)) != 0
print(sys.prefix, factorial(12), expit(0))
`
	out, err := Run(context.Background(), venv, code, false, nil)
	if err != nil || !strings.Contains(out.Text, "/venv 479001600 0.5") {
		t.Fatalf("offline: %+v %v", out, err)
	}
	out, err = Run(context.Background(), venv, `import lolo_http
try: lolo_http.get('https://example.org/other')
except ValueError: print('denied')
print(b'Example Domain' in lolo_http.get('https://example.org/'))`, true, []string{"https://example.org/"})
	if err != nil || out.Text != "denied\nTrue\n" {
		t.Fatalf("owner: %+v %v", out, err)
	}
}

func TestInstalledFileSandbox(t *testing.T) {
	venv := os.Getenv("LOLO_TEST_VENV")
	if venv == "" {
		t.Skip("requires installed Python sandbox")
	}
	out, err := RunFile(context.Background(), venv, "from pathlib import Path\np=Path('/inputs/source')\nPath('/outputs/result').write_bytes(p.read_bytes().upper())", []byte("sample"))
	if err != nil || string(out.File) != "SAMPLE" {
		t.Fatalf("file round trip: %q %v", out.File, err)
	}
}

func TestInstalledMultiFileMerge(t *testing.T) {
	venv := os.Getenv("LOLO_TEST_VENV")
	if venv == "" {
		t.Skip("requires installed file sandbox")
	}
	code := "import json,pathlib\nroot=pathlib.Path('/inputs')\na=json.loads((root/'source').read_bytes());b=json.loads((root/'source2').read_bytes())\npathlib.Path('/outputs/result').write_text(json.dumps(a+b))"
	out, err := RunFile(t.Context(), venv, code, []byte("[1]"), []byte("[2]"))
	if err != nil || string(out.File) != "[1, 2]" {
		t.Fatal(out, err)
	}
}
