-- HWP documents and PowerPoint presentations are shown as they look: the
-- server has each converted to PDF (deploy/podman/study-convert) and keeps
-- that PDF as the material's file, with the text of its pages, so the lecture
-- screen, notes and transcripts go by the PDF's pages as with an uploaded PDF.
--
-- materials.source_file is the original HWP, HWPX or PPTX of a converted
-- material ('' for the others), of source_size bytes; size stays the bytes
-- of file, the PDF. pdf_state: '' (nothing to convert, or a PDF
-- from the start), 'pending' (to be converted), 'done', or 'failed', with
-- pdf_reason the code of why (the material stays text with pages).
ALTER TABLE materials ADD COLUMN source_file TEXT NOT NULL DEFAULT '';
ALTER TABLE materials ADD COLUMN source_size INTEGER NOT NULL DEFAULT 0; -- bytes of source_file; size is file's
ALTER TABLE materials ADD COLUMN pdf_state TEXT NOT NULL DEFAULT '' CHECK (pdf_state IN ('', 'pending', 'done', 'failed'));
ALTER TABLE materials ADD COLUMN pdf_reason TEXT NOT NULL DEFAULT '';

-- An upload waiting to be sorted is converted when it arrives: pdf_file is
-- the PDF of an HWP or PPTX upload, pdf_reason why there is none.
ALTER TABLE inbox_items ADD COLUMN pdf_file TEXT NOT NULL DEFAULT '';
ALTER TABLE inbox_items ADD COLUMN pdf_size INTEGER NOT NULL DEFAULT 0;
ALTER TABLE inbox_items ADD COLUMN pdf_reason TEXT NOT NULL DEFAULT '';

-- The HWP and PPTX materials there are: text with pages. The server converts
-- them after it starts.
UPDATE materials SET pdf_state = 'pending' WHERE kind = 'text' AND pages > 0;
