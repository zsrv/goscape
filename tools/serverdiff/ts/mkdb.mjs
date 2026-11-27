// Creates db.template.sqlite from the reference's single-world migration, the
// way `prisma migrate deploy` would (the prisma engine binary cannot be
// fetched in the sandbox; the SQL is applied verbatim instead).
import fs from 'fs';
import { DatabaseSync } from 'node:sqlite';

const dir = 'prisma/singleworld/migrations';
fs.rmSync('db.template.sqlite', { force: true });
const db = new DatabaseSync('db.template.sqlite');
for (const name of fs.readdirSync(dir).sort()) {
    const sql = `${dir}/${name}/migration.sql`;
    if (fs.existsSync(sql)) {
        db.exec(fs.readFileSync(sql, 'utf8'));
        console.log('applied', name);
    }
}
db.close();
