"""RDD2022の損傷コード。0番は背景としてtorchvisionが使う。"""

CODES = ["background", "D00", "D10", "D20", "D40"]

NAMES = {
    "D00": "縦ひび",
    "D10": "横ひび",
    "D20": "亀甲状のひび",
    "D40": "穴（ポットホール）",
}

CODE_TO_ID = {code: i for i, code in enumerate(CODES) if i > 0}
