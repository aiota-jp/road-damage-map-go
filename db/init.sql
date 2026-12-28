CREATE TABLE analyses (
    id            bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    created_at    timestamptz NOT NULL DEFAULT now(),
    file_name     text        NOT NULL,
    width         integer     NOT NULL,
    height        integer     NOT NULL,
    latitude      double precision CHECK (latitude BETWEEN -90 AND 90),
    longitude     double precision CHECK (longitude BETWEEN -180 AND 180),
    model_version text        NOT NULL,
    inference_ms  integer     NOT NULL,
    verdict       text        NOT NULL CHECK (verdict IN ('detected', 'uncertain', 'not_found')),
    detections    jsonb       NOT NULL,
    review        text        NOT NULL DEFAULT 'unreviewed'
                              CHECK (review IN ('unreviewed', 'correct', 'wrong')),
    review_note   text        NOT NULL DEFAULT '',
    photo_source  text        NOT NULL,
    photo_name    text        NOT NULL,
    photo_hash    text        NOT NULL,
    CHECK ((latitude IS NULL) = (longitude IS NULL))
);

-- 画面から追加した写真の撮影場所。写真からは取り除くため、ここに残す
CREATE TABLE photo_positions (
    name      text PRIMARY KEY,
    latitude  double precision NOT NULL,
    longitude double precision NOT NULL
);
