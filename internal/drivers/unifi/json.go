package unifi

import "nettoolbox/internal/drivers/nms"

type (
	num           = nms.Num
	flag          = nms.Flag
	text          = nms.Text
	list[T any]   = nms.List[T]
	object[T any] = nms.Object[T]
	cached[T any] = nms.Cached[T]
)
