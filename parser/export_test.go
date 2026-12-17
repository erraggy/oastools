package parser

// LinksFollowed returns how many chain links r has followed one at a time.
func (r *RefResolver) LinksFollowed() int64 {
	return r.linksFollowed
}
