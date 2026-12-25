# benchstat prints a signed percentage only for significant changes.
/^Benchmark/ || /\(p=/ {
    for (i = 1; i <= NF; ++i) {
        if ($i ~ /^\+[0-9.]+%$/ && $i + 0 > 25) {
            print "Regression above 25%:", $0
            failed = 1
        }
    }
    if (/\(p=/) compared++
}
END {
    if (!compared) print "No statistical comparisons found"
    exit (failed || !compared)
}
