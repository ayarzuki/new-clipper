"""Generate parity goldens from the Python ai-clipper reference.

Usage: python scripts/dev/gen_goldens.py <ai-clipper-dir> <new-clipper-dir>
"""
import json
import shutil
import sys
import tempfile
from pathlib import Path

ref = Path(sys.argv[1]).resolve()
out = Path(sys.argv[2]).resolve()
sys.path.insert(0, str(ref))
import clipper  # noqa: E402

tmp = Path(tempfile.mkdtemp())
clipper.WORK_DIR = tmp
p = clipper.ClipperPipeline("golden", "golden", fake=True)
p.job_dir.mkdir(parents=True, exist_ok=True)
p._run_asr()
p._run_normalize()
p._run_select()

shutil.copy(p.transcript_file, out / "internal/transcript/testdata/fake_transcript.json")
shutil.copy(p.segments_file, out / "internal/captions/testdata/fake_clips.json")

transcript = json.loads(p.transcript_file.read_text(encoding="utf-8"))
clips = json.loads(p.segments_file.read_text(encoding="utf-8"))
ids = [t["id"] for t in json.loads((ref / "static/caption-templates.json").read_text(encoding="utf-8"))]
n = 0
for tid in ids:
    tpl = clipper.load_template_config(tid)
    for c in clips:
        dst = out / f"internal/captions/testdata/ass/{tid}_{c['id']}.ass"
        with open(dst, "w", encoding="utf-8", newline="") as f:
            f.write(p._build_ass(c, transcript, tpl))
        n += 1
shutil.rmtree(tmp)
print(f"wrote {n} ass goldens + 2 json")
