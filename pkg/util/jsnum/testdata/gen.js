// Generates vectors.json: the reference results for jsnum_test.go.
// Run with a JavaScript runtime:  bun gen.js > vectors.json   (or node)
const inputs = [
    '', ' ', '0', '-0', '+0', '1', '-1', '+1', '42', '007', '010', '-010', '0x10', '0X10', '-0x10', '+0x1f', '0x', '0xg', '0x-5', '0b11', '0o17', '0B11', '0O17',
    '12abc', 'abc', 'abc12', '1.9', '-1.9', '.5', '5.', '.', '-.5', '1e3', '1E3', '1e+3', '1e-3', '1e', 'e3', '1_000', '1,000', ' 12', '12 ', '\t12\n', '\u00a012\u00a0', '\ufeff7', '\u30007',
    '- 1', '--1', '+-1', '1 2', '1x', 'x1', 'Infinity', '-Infinity', '+Infinity', 'infinity', 'inf', 'NaN', 'nan', 'null', 'undefined', 'true',
    '2147483647', '2147483648', '-2147483648', '-2147483649', '4294967295', '4294967296', '4294967301', '65535', '65536', '65541', '-65541', '255', '256', '-1.5',
    '9007199254740991', '9007199254740992', '9007199254740993', '18446744073709551615', '18446744073709551616', '18446744073709553664', '-18446744073709553664',
    '123456789012345678901234567890', '0xffffffff', '0x100000000', '0xfffffffffffffffff', '0x1p3', '0x1.8', '1.5e300', '1e400', '-1e400',
    '9'.repeat(400), '0.1', '100.99kg', '1.5.2', '1..5', '0.0000001', '5e-324', '1.7976931348623157e308', '1.7976931348623159e308',
    'ff', 'FF', 'zz', '7z', '10', '-ff', ' ff', '0xff ', '1\u2028', '\r\n5\r\n', '\u0663', '\uff11\uff12'
];
const num = v => (Number.isNaN(v) ? 'NaN' : v === Infinity ? 'Infinity' : v === -Infinity ? '-Infinity' : Object.is(v, -0) ? '-0' : String(v));
// ToInt is observed through the writes a Packet does: DataView.setUint8/16/32.
const dv = new DataView(new ArrayBuffer(4));
const wrap = v => {
    dv.setUint8(0, v);
    const u8 = dv.getUint8(0);
    dv.setUint16(0, v);
    const u16 = dv.getUint16(0);
    dv.setUint32(0, v);
    const u32 = dv.getUint32(0);
    return [u8, u16, u32];
};
const out = inputs.map(s => ({
    in: s,
    parseInt: num(parseInt(s)),
    parseInt16: num(parseInt(s, 16)),
    number: num(Number(s)),
    wrapParseInt: wrap(parseInt(s)),
    wrapNumber: wrap(Number(s))
}));
console.log(JSON.stringify(out, null, 1));
