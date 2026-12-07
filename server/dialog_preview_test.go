package main

import (
	"bytes"
	"errors"
	"image/png"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin/plugintest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// previewElements returns the dialog's preview elements by name, including those in sections.
func previewElements(elements []model.DialogElement) map[string]model.DialogElement {
	found := map[string]model.DialogElement{}
	for _, e := range elements {
		if e.Type == "preview" {
			found[e.Name] = e
		}
		if e.CollapsibleConfig != nil {
			for name, nested := range previewElements(e.CollapsibleConfig.Elements) {
				found[name] = nested
			}
		}
	}
	return found
}

func TestPreviewDialogIsValid(t *testing.T) {
	files := previewFiles{PDF: model.NewId(), Image: model.NewId(), LargePDF: model.NewId(), Missing: model.NewId()}
	d := getDialogPreview(files)
	require.NoError(t, d.IsValid())

	previews := previewElements(d.Elements)
	for name, want := range map[string]struct {
		fileID    string
		subType   string
		maxHeight int
		label     bool
	}{
		"pdf_inline":     {fileID: files.PDF, label: true},
		"pdf_first_page": {fileID: files.PDF, subType: "first_page", maxHeight: 250, label: true},
		"pdf_file":       {fileID: files.PDF, subType: "file", label: true},
		"image":          {fileID: files.Image, label: true},
		"image_cropped":  {fileID: files.Image, maxHeight: 120, label: true},
		"large_pdf":      {fileID: files.LargePDF, label: true},
		"missing_file":   {fileID: files.Missing, label: true},
		"attachment":     {fileID: files.PDF, subType: "first_page"},
	} {
		t.Run(name, func(t *testing.T) {
			e, ok := previews[name]
			require.True(t, ok, "missing preview %q", name)
			require.NotNil(t, e.PreviewConfig)
			assert.Equal(t, want.fileID, e.PreviewConfig.FileID)
			assert.Equal(t, want.subType, e.SubType)
			assert.Equal(t, want.maxHeight, e.PreviewConfig.MaxHeight)
			assert.Equal(t, want.label, e.DisplayName != "")
		})
	}

	// One input, so a submission shows that previews send nothing.
	var inputs []string
	for _, e := range d.Elements {
		if e.Type != "preview" && e.Type != "collapsible" {
			inputs = append(inputs, e.Name)
		}
	}
	assert.Equal(t, []string{"comments"}, inputs)
}

func TestBuildPreviewPdf(t *testing.T) {
	pdf := string(buildPreviewPdf(6))
	assert.True(t, strings.HasPrefix(pdf, "%PDF-"))
	assert.Contains(t, pdf, "/Count 6")
	assert.True(t, strings.HasSuffix(pdf, "%%EOF\n"))
}

func TestBuildLargePreviewPdf(t *testing.T) {
	pdf := buildLargePreviewPdf()
	assert.Greater(t, len(pdf), previewInlineSizeLimit)
	assert.True(t, bytes.HasPrefix(pdf, []byte("%PDF-")))
	assert.True(t, bytes.HasSuffix(pdf, []byte("%%EOF\n")))
}

func TestBuildPreviewPng(t *testing.T) {
	img, err := png.Decode(bytes.NewReader(buildPreviewPng(480, 320)))
	require.NoError(t, err)
	assert.Equal(t, 480, img.Bounds().Dx())
	assert.Equal(t, 320, img.Bounds().Dy())
}

func TestUploadPreviewFileUploadsOncePerChannel(t *testing.T) {
	api := &plugintest.API{}
	for _, channelID := range []string{"channel-a", "channel-b"} {
		session := &model.UploadSession{Id: "session-" + channelID}
		api.On("CreateUploadSession", mock.MatchedBy(func(us *model.UploadSession) bool {
			return us.ChannelId == channelID && us.UserId == "bot-id" && us.Filename == "demo.pdf" &&
				us.Type == model.UploadTypeAttachment && us.FileSize == 3
		})).Return(session, nil).Once()
		api.On("UploadData", session, mock.Anything).Return(&model.FileInfo{Id: "file-" + channelID}, nil).Once()
	}
	api.On("GetFileInfo", "file-channel-a").Return(&model.FileInfo{Id: "file-channel-a"}, nil).Once()
	p := newHookTestPlugin(api, &configuration{})
	build := func() []byte { return []byte("pdf") }

	for range 2 {
		id, err := p.uploadPreviewFile("channel-a", "demo.pdf", build)
		require.NoError(t, err)
		assert.Equal(t, "file-channel-a", id)
	}
	id, err := p.uploadPreviewFile("channel-b", "demo.pdf", build)
	require.NoError(t, err)
	assert.Equal(t, "file-channel-b", id)
	api.AssertExpectations(t)
}

func TestUploadPreviewFileRetriesAfterAFailure(t *testing.T) {
	api := &plugintest.API{}
	api.On("CreateUploadSession", mock.Anything).Return(nil, errors.New("disk full")).Once()
	api.On("CreateUploadSession", mock.Anything).Return(&model.UploadSession{Id: "session"}, nil).Once()
	api.On("UploadData", mock.Anything, mock.Anything).Return(&model.FileInfo{Id: "file-id"}, nil).Once()
	p := newHookTestPlugin(api, &configuration{})
	build := func() []byte { return []byte("pdf") }

	_, err := p.uploadPreviewFile("channel-id", "demo.pdf", build)
	require.Error(t, err)

	id, err := p.uploadPreviewFile("channel-id", "demo.pdf", build)
	require.NoError(t, err)
	assert.Equal(t, "file-id", id)
	api.AssertExpectations(t)
}

func TestUploadPreviewFileReuploadsADeletedFile(t *testing.T) {
	api := &plugintest.API{}
	api.On("CreateUploadSession", mock.Anything).Return(&model.UploadSession{Id: "session"}, nil).Twice()
	api.On("UploadData", mock.Anything, mock.Anything).Return(&model.FileInfo{Id: "old-id"}, nil).Once()
	api.On("UploadData", mock.Anything, mock.Anything).Return(&model.FileInfo{Id: "new-id"}, nil).Once()
	api.On("GetFileInfo", "old-id").Return(nil, model.NewAppError("GetFileInfo", "not_found", nil, "", http.StatusNotFound)).Once()
	p := newHookTestPlugin(api, &configuration{})
	build := func() []byte { return []byte("pdf") }

	_, err := p.uploadPreviewFile("channel-id", "demo.pdf", build)
	require.NoError(t, err)

	id, err := p.uploadPreviewFile("channel-id", "demo.pdf", build)
	require.NoError(t, err)
	assert.Equal(t, "new-id", id)
	api.AssertExpectations(t)
}

func TestUploadPreviewFileReturnsLookupErrors(t *testing.T) {
	api := &plugintest.API{}
	api.On("CreateUploadSession", mock.Anything).Return(&model.UploadSession{Id: "session"}, nil).Once()
	api.On("UploadData", mock.Anything, mock.Anything).Return(&model.FileInfo{Id: "file-id"}, nil).Once()
	api.On("GetFileInfo", "file-id").Return(nil, model.NewAppError("GetFileInfo", "db_error", nil, "", http.StatusInternalServerError)).Twice()
	p := newHookTestPlugin(api, &configuration{})
	build := func() []byte { return []byte("pdf") }

	_, err := p.uploadPreviewFile("channel-id", "demo.pdf", build)
	require.NoError(t, err)

	// A failed lookup neither uploads again nor forgets the cached file.
	for range 2 {
		_, err = p.uploadPreviewFile("channel-id", "demo.pdf", build)
		require.Error(t, err)
	}
	api.AssertExpectations(t)
}

func previewCommandAPI() *plugintest.API {
	api := &plugintest.API{}
	siteURL := "http://localhost:8065"
	api.On("GetConfig").Return(&model.Config{ServiceSettings: model.ServiceSettings{SiteURL: &siteURL}})
	return api
}

func TestDialogPreviewCommandOpensDialogWithUploadedFiles(t *testing.T) {
	api := previewCommandAPI()
	api.On("CreateUploadSession", mock.Anything).Return(func(us *model.UploadSession) (*model.UploadSession, error) {
		return us, nil
	})
	api.On("UploadData", mock.Anything, mock.Anything).Return(func(us *model.UploadSession, _ io.Reader) (*model.FileInfo, error) {
		return &model.FileInfo{Id: "id-" + us.Filename}, nil
	})

	var opened model.OpenDialogRequest
	api.On("OpenInteractiveDialog", mock.MatchedBy(func(req model.OpenDialogRequest) bool {
		opened = req
		return true
	})).Return(nil).Once()

	p := newHookTestPlugin(api, &configuration{})
	resp := p.executeCommandDialog(&model.CommandArgs{Command: "/dialog preview", ChannelId: "channel-id", TriggerId: "trigger-id"})

	assert.Equal(t, &model.CommandResponse{}, resp)
	assert.Equal(t, "trigger-id", opened.TriggerId)
	assert.Equal(t, "http://localhost:8065/plugins/"+manifest.Id+"/dialog/3", opened.URL)
	previews := previewElements(opened.Dialog.Elements)
	assert.Equal(t, "id-"+previewPdfName, previews["pdf_inline"].PreviewConfig.FileID)
	assert.Equal(t, "id-"+previewImageName, previews["image"].PreviewConfig.FileID)
	assert.Equal(t, "id-"+previewLargePdfName, previews["large_pdf"].PreviewConfig.FileID)
	assert.True(t, model.IsValidId(previews["missing_file"].PreviewConfig.FileID))
	api.AssertExpectations(t)
}

func TestDialogPreviewCommandReportsUploadFailure(t *testing.T) {
	api := previewCommandAPI()
	api.On("CreateUploadSession", mock.Anything).Return(nil, errors.New("disk full"))
	api.On("LogError", mock.Anything, mock.Anything, mock.Anything)
	p := newHookTestPlugin(api, &configuration{})

	resp := p.executeCommandDialog(&model.CommandArgs{Command: "/dialog preview", ChannelId: "channel-id", TriggerId: "trigger-id"})

	assert.Equal(t, model.CommandResponseTypeEphemeral, resp.ResponseType)
	assert.Equal(t, "Preview files could not be uploaded.", resp.Text)
	api.AssertNotCalled(t, "OpenInteractiveDialog", mock.Anything)
}
