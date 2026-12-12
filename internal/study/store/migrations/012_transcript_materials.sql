-- A class transcript may cover several lecture PDFs (item: 긴 수업 녹취).
--
-- The PDFs a transcript was placed on, in the order they were taught. The
-- pages of a transcript's paragraphs (page, page_from, page_to) count through
-- these PDFs one after another: page first_page + 1 is page 1 of the PDF at
-- this position. transcripts.material_id is the PDF at position 0. Deleting
-- any of the PDFs deletes the transcript (store.DeleteMaterial).
CREATE TABLE IF NOT EXISTS transcript_materials (
    user_id       INTEGER NOT NULL,
    transcript_id INTEGER NOT NULL,
    position      INTEGER NOT NULL,
    material_id   INTEGER NOT NULL,
    first_page    INTEGER NOT NULL, -- pages of the PDFs before this one
    pages         INTEGER NOT NULL,
    PRIMARY KEY (user_id, transcript_id, position),
    UNIQUE (user_id, transcript_id, material_id),
    FOREIGN KEY (user_id, transcript_id) REFERENCES transcripts (user_id, id) ON DELETE CASCADE,
    FOREIGN KEY (user_id, material_id) REFERENCES materials (user_id, id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS transcript_materials_by_material ON transcript_materials (user_id, material_id);

-- Every transcript so far covers one PDF.
INSERT INTO transcript_materials (user_id, transcript_id, position, material_id, first_page, pages)
SELECT t.user_id, t.id, 0, t.material_id, 0, m.pages
FROM transcripts t JOIN materials m ON m.user_id = t.user_id AND m.id = t.material_id
WHERE NOT EXISTS (SELECT 1 FROM transcript_materials l WHERE l.user_id = t.user_id AND l.transcript_id = t.id);
