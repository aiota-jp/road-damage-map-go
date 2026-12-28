export const VERDICT = { detected: "検出あり", uncertain: "要確認", not_found: "候補なし" };
export const REVIEW = { unreviewed: "未確認", correct: "正しい", wrong: "誤り" };
export const DETECT_THRESHOLD = 0.5;
export const percent = (score: number) => `${Math.round(score * 100)}%`;
