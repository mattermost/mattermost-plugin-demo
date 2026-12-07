package main

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"strings"

	"github.com/mattermost/mattermost/server/public/model"
)

// Clients show a larger PDF, or an image with no preview image, as a file card instead of
// rendering it, so opening the dialog doesn't download it.
const previewInlineSizeLimit = 10 * 1024 * 1024

const (
	previewPdfName      = "preview-demo.pdf"
	previewImageName    = "preview-demo.png"
	previewLargePdfName = "preview-demo-large.pdf"
)

// previewFiles holds the file IDs the preview dialog shows.
type previewFiles struct {
	PDF      string
	Image    string
	LargePDF string

	// A valid ID that matches no file, to show the "Preview unavailable" state.
	Missing string
}

// uploadPreviewFile uploads a generated file to the channel as the bot without posting it,
// once per channel and name. Channel members can read unposted files, so previews render.
//
// It uses an upload session: p.API.UploadFile leaves the file with no channel, so nobody
// could read it until it was posted.
func (p *Plugin) uploadPreviewFile(channelID, name string, build func() []byte) (string, error) {
	p.previewFileIDsMu.Lock()
	defer p.previewFileIDsMu.Unlock()

	key := channelID + ":" + name
	if id, ok := p.previewFileIDs[key]; ok {
		// Reuse the file unless it was deleted since, for example by data retention.
		_, appErr := p.API.GetFileInfo(id)
		if appErr == nil {
			return id, nil
		}
		if appErr.StatusCode != http.StatusNotFound {
			return "", appErr
		}
		delete(p.previewFileIDs, key)
	}

	data := build()
	us, err := p.API.CreateUploadSession(&model.UploadSession{
		Id:        model.NewId(),
		Type:      model.UploadTypeAttachment,
		UserId:    p.botID,
		ChannelId: channelID,
		Filename:  name,
		FileSize:  int64(len(data)),
	})
	if err != nil {
		return "", err
	}
	info, err := p.API.UploadData(us, bytes.NewReader(data))
	if err != nil {
		return "", err
	}

	if p.previewFileIDs == nil {
		p.previewFileIDs = map[string]string{}
	}
	p.previewFileIDs[key] = info.Id
	return info.Id, nil
}

// getPreviewFiles uploads the preview dialog's files to the channel, the first time only.
func (p *Plugin) getPreviewFiles(channelID string) (previewFiles, error) {
	files := previewFiles{Missing: model.NewId()}
	var err error
	if files.PDF, err = p.uploadPreviewFile(channelID, previewPdfName, func() []byte { return buildPreviewPdf(6) }); err != nil {
		return files, err
	}
	if files.Image, err = p.uploadPreviewFile(channelID, previewImageName, func() []byte { return buildPreviewPng(480, 320) }); err != nil {
		return files, err
	}
	if files.LargePDF, err = p.uploadPreviewFile(channelID, previewLargePdfName, buildLargePreviewPdf); err != nil {
		return files, err
	}
	return files, nil
}

func getDialogPreview(files previewFiles) model.Dialog {
	return model.Dialog{
		CallbackId:     "preview_demo",
		Title:          "Preview Demo",
		IconURL:        "http://www.mattermost.org/wp-content/uploads/2016/04/icon.png",
		SubmitLabel:    "Submit",
		NotifyOnCancel: true,
		State:          dialogStateSome,
		IntroductionText: "**Preview elements** show a file in the dialog. They are display-only: " +
			"nothing is submitted for them. Select a preview to open the file. Requires server 12.3 or later.",
		Elements: []model.DialogElement{{
			DisplayName:   "PDF viewer",
			Name:          "pdf_inline",
			Type:          "preview",
			PreviewConfig: &model.DialogPreviewConfig{FileID: files.PDF},
			HelpText:      "Default mode: every page, in a viewer one page tall.",
		}, {
			DisplayName:   "PDF first page",
			Name:          "pdf_first_page",
			Type:          "preview",
			PreviewConfig: &model.DialogPreviewConfig{FileID: files.PDF, MaxHeight: 250},
			SubType:       "first_page",
			HelpText:      "`subtype: \"first_page\"`, cropped by `preview_config.max_height: 250`.",
		}, {
			DisplayName:   "PDF file card",
			Name:          "pdf_file",
			Type:          "preview",
			PreviewConfig: &model.DialogPreviewConfig{FileID: files.PDF},
			SubType:       "file",
			HelpText:      "`subtype: \"file\"`: a file card instead of a preview.",
		}, {
			DisplayName:   "Image",
			Name:          "image",
			Type:          "preview",
			PreviewConfig: &model.DialogPreviewConfig{FileID: files.Image},
			HelpText:      "Shown at its natural size, scaled down only to fit.",
		}, {
			DisplayName:   "Image, cropped",
			Name:          "image_cropped",
			Type:          "preview",
			PreviewConfig: &model.DialogPreviewConfig{FileID: files.Image, MaxHeight: 120},
			HelpText:      "`preview_config.max_height: 120` crops it.",
		}, {
			DisplayName:   "Large PDF",
			Name:          "large_pdf",
			Type:          "preview",
			PreviewConfig: &model.DialogPreviewConfig{FileID: files.LargePDF},
			HelpText:      "Over 10 MB, so it shows as a file card.",
		}, {
			DisplayName:   "Missing file",
			Name:          "missing_file",
			Type:          "preview",
			PreviewConfig: &model.DialogPreviewConfig{FileID: files.Missing},
			HelpText:      "A file ID that matches no file.",
		}, {
			DisplayName: "Unlabeled preview",
			Name:        "attachment_section",
			Type:        "collapsible",
			CollapsibleConfig: &model.DialogElementCollapsibleConfig{
				Elements: []model.DialogElement{{
					// No display_name: the section heading labels it.
					Name:          "attachment",
					Type:          "preview",
					PreviewConfig: &model.DialogPreviewConfig{FileID: files.PDF},
					SubType:       "first_page",
				}},
			},
		}, {
			DisplayName: "Comments",
			Name:        "comments",
			Type:        "textarea",
			Optional:    true,
			HelpText:    "The only value submitted.",
		}},
	}
}

// buildPreviewPdf builds a PDF with the given number of numbered, letter-size pages.
func buildPreviewPdf(pages int) []byte {
	streams := make([]string, pages)
	for i := range streams {
		streams[i] = fmt.Sprintf("BT /F2 36 Tf 72 680 Td (Page %d of %d) Tj ET\n"+
			"BT /F1 14 Tf 72 640 Td (Interactive dialog preview demo) Tj ET", i+1, pages)
	}
	return assemblePreviewPdf(streams)
}

// buildLargePreviewPdf builds a one-page PDF just over the inline size limit, padded with
// comment lines in its content stream.
func buildLargePreviewPdf() []byte {
	padding := strings.Repeat("% padding to exceed the inline preview size limit\n", previewInlineSizeLimit/50+1)
	return assemblePreviewPdf([]string{padding + "BT /F2 36 Tf 72 680 Td (Large PDF) Tj ET"})
}

// assemblePreviewPdf wraps page content streams in a PDF 1.4 file. Objects: 1 catalog,
// 2 page tree, 3-4 fonts, then a page and its content stream per page. All text is ASCII,
// so string length equals byte length.
func assemblePreviewPdf(pageStreams []string) []byte {
	pageObjNum := func(i int) int { return 5 + i*2 }

	kids := make([]string, len(pageStreams))
	for i := range pageStreams {
		kids[i] = fmt.Sprintf("%d 0 R", pageObjNum(i))
	}
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), len(pageStreams)),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica-Bold >>",
	}
	for i, stream := range pageStreams {
		objects = append(objects,
			fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 3 0 R /F2 4 0 R >> >> /Contents %d 0 R >>", pageObjNum(i)+1),
			fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(stream), stream),
		)
	}

	var b strings.Builder
	b.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objects))
	for i, obj := range objects {
		offsets[i] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, obj)
	}
	xrefOffset := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for _, o := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xrefOffset)
	return []byte(b.String())
}

// buildPreviewPng builds a solid-color PNG with a darker border, so cropping is visible.
func buildPreviewPng(width, height int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	fill := color.RGBA{R: 74, G: 125, B: 209, A: 255}
	border := color.RGBA{R: 30, G: 50, B: 100, A: 255}
	for y := range height {
		for x := range width {
			if x < 8 || y < 8 || x >= width-8 || y >= height-8 {
				img.Set(x, y, border)
			} else {
				img.Set(x, y, fill)
			}
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}
