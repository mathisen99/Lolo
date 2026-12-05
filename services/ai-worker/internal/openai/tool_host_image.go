package openai

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"lolo.local/ai-worker/internal/features/artifacts"
	"lolo.local/ai-worker/internal/features/hostimage"
	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
)

func (g *Generator) publishHostImage(ctx context.Context, q v1.Request, path string, meta v1.ToolCall, args json.RawMessage, authorize func(string, string) error) (outcome, error) {
	if g.run == nil || g.run.id != "main" || g.run.plan.ReviewPrevious || !q.OwnerBudget || !q.HostShell || !q.ToolAccess.Has(toolspec.HostBash.Name, "") {
		return outcome{}, errors.New("not_permitted")
	}
	if !hostimage.Path(path) {
		return outcome{}, errors.New("invalid_file_arguments")
	}
	named := slices.Contains(strings.Fields(q.Ask.Text), path) || strings.Contains(q.Ask.Text, "'"+path+"'") || strings.Contains(q.Ask.Text, "\""+path+"\"")
	if !named && !g.run.hostImages[path] {
		return outcome{result: v1.ToolResult{Data: "Supply a path named by the owner or print the requested file's absolute path on a separate stdout line with owner_bash."}}, errors.New("host_image_path_unconfirmed")
	}
	out := g.actionScope(ctx, q, toolspec.HostImage, meta, args, false)
	if out.result.Status != "ok" {
		return out, nil
	}
	if err := authorize("", ""); err != nil {
		return out, err
	}
	uploader, ok := g.images.(interface {
		UploadFile(context.Context, string, string, []byte) (string, error)
	})
	files, _ := ctx.Value(filesKey{}).(*artifacts.Set)
	if !ok || files == nil {
		return out, errors.New("file_publisher_unavailable")
	}
	file, err := hostimage.Read(path)
	if err != nil {
		return out, err
	}
	sum := sha256.Sum256(file.Data)
	link, err := files.Publish("host-image/"+hex.EncodeToString(sum[:]), func() (string, error) {
		return uploader.UploadFile(ctx, file.Name, file.MIME, file.Data)
	})
	if err != nil || !v1.PasteViewerURL(link) {
		return out, errors.New("file_publish_unconfirmed")
	}
	out.result = v1.ToolResult{Status: "ok", Count: 1, Data: link, ResourceURLs: []string{link}}
	out.detail = link
	return out, nil
}
