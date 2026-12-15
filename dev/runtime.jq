length == 1 and (.[0] |
    .private == true and
    .engines.node == $node and
    .packageManager == ("npm@" + $npm)
)
