// The rules of tools/apicheck/ruleset.yaml that vacuum has no function for.
//
// One function with an option, `check`, that names the rule. It is given the
// whole document, unresolved, and follows the references itself, so that what
// is reused is looked at where it is written. Every message says where.

function getSchema() {
    return {
        name: "apiStandard",
        description: "goscape's own rules for an API document; functionOptions.check names the one to run"
    };
}

const METHODS = ["get", "post", "put", "patch", "delete", "options", "head", "trace"];
const PROBLEM = "application/problem+json";
// Request headers that a standard of the web writes otherwise than we would.
const STANDARD_HEADERS = ["Last-Event-ID"];
// What a stream answers with: it goes on by itself, and has no pages.
const STREAM = "text/event-stream";

function runRule(doc) {
    const check = CHECKS[context.ruleAction.functionOptions.check];
    if (!check) {
        return [{message: "ruleset.yaml names a check that apiStandard.js does not have"}];
    }
    const found = [];
    check(doc, (where, what) => found.push({message: where + ": " + what}));
    return found;
}

function deref(doc, node) {
    while (node && node.$ref) {
        node = node.$ref.replace(/^#\//, "").split("/").reduce(
            (at, key) => at && at[key.replace(/~1/g, "/").replace(/~0/g, "~")], doc);
    }
    return node || {};
}

// operations calls f(op, params, name) for every operation. params are the
// path's and the operation's own, resolved.
function operations(doc, f) {
    for (const [path, item] of Object.entries(doc.paths || {})) {
        for (const method of METHODS) {
            if (item[method]) {
                const params = (item.parameters || []).concat(item[method].parameters || []).map(p => deref(doc, p));
                f(item[method], params, method.toUpperCase() + " " + path, method, path);
            }
        }
    }
}

// parameters calls f(param, where) for every parameter, where it is written.
function parameters(doc, f) {
    for (const [name, p] of Object.entries((doc.components || {}).parameters || {})) {
        f(p, "components.parameters." + name);
    }
    for (const [path, item] of Object.entries(doc.paths || {})) {
        (item.parameters || []).filter(p => !p.$ref).forEach(p => f(p, path + " parameter " + p.name));
        for (const method of METHODS) {
            ((item[method] || {}).parameters || []).filter(p => !p.$ref).forEach(
                p => f(p, method.toUpperCase() + " " + path + " parameter " + p.name));
        }
    }
}

// schemas calls f(schema, where, name) for every schema, those inside another
// included; name is the property it is the value of, if it is one.
function schemas(doc, f) {
    const walk = (s, where, name) => {
        if (!s || typeof s !== "object") {
            return;
        }
        f(s, where, name);
        for (const [k, v] of Object.entries(s.properties || {})) {
            walk(v, where + "." + k, k);
        }
        walk(s.items, where + "[]");
        for (const key of ["allOf", "anyOf", "oneOf"]) {
            (s[key] || []).forEach((v, i) => walk(v, where + "." + key + "[" + i + "]"));
        }
        if (typeof s.additionalProperties === "object") {
            walk(s.additionalProperties, where + ".*");
        }
    };
    const c = doc.components || {};
    for (const [name, s] of Object.entries(c.schemas || {})) {
        walk(s, "components.schemas." + name);
    }
    parameters(doc, (p, where) => walk(p.schema, where));
    media(doc, (m, where) => walk(m.schema, where));
}

// media calls f(mediaType, where, contentType) for every body, where it is
// written.
function media(doc, f) {
    const each = (holder, where) => {
        for (const [type, m] of Object.entries((holder && holder.content) || {})) {
            f(m, where + " " + type, type);
        }
    };
    const c = doc.components || {};
    for (const [name, r] of Object.entries(c.responses || {})) {
        each(r, "components.responses." + name);
    }
    for (const [name, b] of Object.entries(c.requestBodies || {})) {
        each(b, "components.requestBodies." + name);
    }
    operations(doc, (op, _, name) => {
        each(op.requestBody, name + " request body");
        for (const [status, r] of Object.entries(op.responses || {})) {
            each(r, name + " " + status);
        }
    });
}

const hasExample = x => x.example !== undefined || (x.examples && Object.keys(x.examples).length > 0);
const segments = path => path.split("/").filter(s => s !== "");
const isParam = segment => segment.startsWith("{");

const STATUSES = [200, 201, 202, 203, 204, 301, 302, 304, 400, 401, 403, 404, 405, 406, 409, 410, 415, 429, 500, 502, 503, 504];
const SUCCESSES = {
    get: [200, 203], post: [200, 201, 202], put: [200, 201, 202], patch: [200, 202, 204], delete: [200, 204],
    options: [200, 204], head: [200], trace: [200]
};

const CHECKS = {
    documentVersion(doc, report) {
        if (!/^\d+\.\d+\.\d+$/.test(String((doc.info || {}).version))) {
            report("info.version", "must be a version of three numbers, as in 1.4.0");
        }
    },

    unfinishedText(doc, report) {
        const walk = (node, where) => {
            if (typeof node === "string") {
                if (/\b(TODO|TBD|FIXME|XXX|lorem ipsum)\b/i.test(node)) {
                    report(where, "has unfinished text in it");
                }
            } else if (node && typeof node === "object") {
                Object.entries(node).forEach(([k, v]) => walk(v, where ? where + "." + k : k));
            }
        };
        walk(doc, "");
    },

    statusCodes(doc, report) {
        operations(doc, (op, _, name, method) => {
            for (const status of Object.keys(op.responses || {})) {
                const n = Number(status);
                if (!STATUSES.includes(n)) {
                    report(name, status + " is not one of the status codes our APIs use");
                } else if (n < 300 && !SUCCESSES[method].includes(n)) {
                    report(name, status + " is not a success for this method; use " + SUCCESSES[method].join(", "));
                }
            }
        });
    },

    // Only a call that takes something can be given something wrong: one that
    // takes nothing has no 400 or 404 to document.
    clientErrors(doc, report) {
        operations(doc, (op, params, name, method, path) => {
            const documented = Object.keys(op.responses || {});
            const takes = params.some(p => p.in === "path" || p.in === "query") || op.requestBody;
            if (takes && !documented.some(s => s.startsWith("4") && s !== "429")) {
                report(name, "takes input and documents no answer to input that is wrong (400, 404, ...)");
            }
            if (path.includes("{") && !documented.includes("404")) {
                report(name, "has a path parameter and documents no 404");
            }
            const secured = op.security || doc.security || [];
            if (secured.length > 0 && !secured.some(s => Object.keys(s).length === 0) &&
                !(documented.includes("401") && documented.includes("403"))) {
                report(name, "needs credentials and does not document both 401 and 403");
            }
        });
    },

    errorFormat(doc, report) {
        operations(doc, (op, _, name) => {
            for (const [status, raw] of Object.entries(op.responses || {})) {
                if (Number(status) < 400) {
                    continue;
                }
                const content = deref(doc, raw).content || {};
                if (Object.keys(content).join() !== PROBLEM) {
                    report(name + " " + status, "an error is " + PROBLEM + " and nothing else");
                    continue;
                }
                const properties = deref(doc, content[PROBLEM].schema).properties || {};
                for (const want of ["type", "title", "status", "detail", "code", "retryable"]) {
                    if (!properties[want]) {
                        report(name + " " + status, "the error has no " + want);
                    }
                }
            }
        });
    },

    examples(doc, report) {
        media(doc, (m, where) => {
            if (!hasExample(m)) {
                report(where, "has no example");
            }
        });
        parameters(doc, (p, where) => {
            if ((p.in === "query" || p.in === "path") && !hasExample(p)) {
                report(where, "has no example");
            }
        });
    },

    described(doc, report) {
        schemas(doc, (s, where, name) => {
            if (name !== undefined && !s.$ref && !s.description) {
                report(where, "has no description");
            }
        });
    },

    shapes(doc, report) {
        schemas(doc, (s, where) => {
            if (s.type === "object" && !s.properties && !s.additionalProperties) {
                report(where, "is an object without properties");
            }
            if (s.type === "array" && !s.items) {
                report(where, "is an array that does not say of what");
            }
            // Software that checks replies against the document would refuse
            // one with a new field in it, and adding would be a breaking change.
            if (s.additionalProperties === false) {
                report(where, "is closed to new properties (additionalProperties: false); leave it open");
            }
        });
    },

    dates(doc, report) {
        schemas(doc, (s, where, name) => {
            if (/(At|Date|Time)$/.test(name || "") && !(s.type === "string" && /^(date|date-time)$/.test(s.format))) {
                report(where, "is named like a time; make it a string with the format date-time or date");
            }
        });
    },

    enumValues(doc, report) {
        schemas(doc, (s, where) => {
            const values = (s.enum || s["x-extensible-enum"] || []).filter(v => typeof v === "string");
            const camel = v => /^([A-Z][a-z0-9]*)+$/.test(v);
            const caps = v => /^[A-Z][A-Z0-9]*(_[A-Z0-9]+)*$/.test(v);
            if (!values.every(camel) && !values.every(caps)) {
                report(where, "enum values are all CamelCase with a capital first, or all ALL_CAPS");
            }
        });
    },

    parameterNames(doc, report) {
        parameters(doc, (p, where) => {
            if (p.in === "header") {
                if (!/^[A-Z][a-z0-9]*(-[A-Z][a-z0-9]*)*$/.test(p.name) && !STANDARD_HEADERS.includes(p.name)) {
                    report(where, "a header is written Like-This");
                }
                if (/^(Authorization|Accept|Content-Type)$/i.test(p.name)) {
                    report(where, "OpenAPI has its own place for this header; do not list it");
                }
            } else if (p.in !== "cookie" && !/^[a-z][a-zA-Z0-9]*$/.test(p.name)) {
                report(where, "a name is written in camelCase");
            }
            if (p.in === "query" && /^(start|end|begin)([A-Z]|$)/.test(p.name)) {
                report(where, "a range is from and to, or min and max");
            }
            if (p.in === "query" && /^(object|array)$/.test(deref(doc, p.schema).type) && !p.style && p.explode === undefined) {
                report(where, "a query parameter is a single value, or says how it is written (style, explode)");
            }
        });
    },

    paging(doc, report) {
        operations(doc, (op, params, name) => {
            const query = params.filter(p => p.in === "query").map(p => p.name);
            const pages = query.filter(n => /^(limit|offset|cursor|count)$/.test(n));
            const limit = params.find(p => p.name === "limit");
            const stream = ((deref(doc, (op.responses || {})["200"]).content) || {})[STREAM];
            if (pages.length > 0 && !limit && !stream) {
                report(name, "pages without a limit parameter");
            }
            if (limit) {
                const s = deref(doc, limit.schema);
                if (s.default === undefined || s.maximum === undefined) {
                    report(name, "limit must say its default and its maximum");
                }
            }
            if (query.includes("sort")) {
                if (pages.some(n => query.indexOf(n) < query.indexOf("sort"))) {
                    report(name, "list sort before the paging parameters");
                }
                if (deref(doc, params.find(p => p.name === "sort").schema).default === undefined) {
                    report(name, "sort must say its default");
                }
            }
        });
    },

    pathShape(doc, report) {
        for (const path of Object.keys(doc.paths || {})) {
            const parts = segments(path);
            parts.forEach((segment, i) => {
                if (!isParam(segment)) {
                    return;
                }
                if (i === 0 || isParam(parts[i - 1])) {
                    report(path, segment + " must follow the name of the collection it is from");
                } else if (!parts[i - 1].endsWith("s")) {
                    report(path, parts[i - 1] + " is a collection; name it in the plural");
                }
            });
        }
    },

    // getPlayer is at /v1/players/{player}: a program that has only the id
    // can tell what it is about.
    operationNames(doc, report) {
        const plain = s => s.replace(/\.[a-z]+$/, "").replace(/[^a-zA-Z0-9]/g, "").toLowerCase().replace(/s$/, "");
        operations(doc, (op, _, name, method, path) => {
            const id = String(op.operationId || "").toLowerCase();
            for (const s of segments(path).filter(s => !isParam(s) && !/^(api|v\d+)$/.test(s))) {
                if (!id.includes(plain(s))) {
                    report(name, "the operationId " + op.operationId + " does not speak of " + s);
                }
            }
        });
    }
};
