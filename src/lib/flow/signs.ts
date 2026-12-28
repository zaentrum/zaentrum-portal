// The signs that are not seen: a copy of server/internal/flow/signs.json, held
// equal to it by copies.test.ts, byte for byte.
export const SIGNS_JSON = String.raw`{
  "hidden": [
    "0000-0008", "000B-001F", "007F-009F",
    "00AD", "034F", "061C", "115F-1160", "17B4-17B5", "180B-180F",
    "200B-200F", "2028-202E", "2060-206F", "3164",
    "FDD0-FDEF", "FEFF", "FFA0", "FFF0-FFFB", "FFFE-FFFF",
    "1BCA0-1BCA3", "1D173-1D17A", "E0000-E0FFF"
  ]
}
`;
