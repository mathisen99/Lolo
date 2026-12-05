package toolspec

var HostImage = Definition{
	Name: "publish_host_image", Minimum: OwnerOnly, Mutation: true,
	Description: "Publish one existing PNG, JPEG, GIF or WebP (up to 20 MiB) from the owner's host to Botbin for 24 hours. Returns the confirmed viewer URL. Uses the configured uploader directly. Accepts an absolute path named by the owner in this request or printed on its own stdout line by a successful owner shell call in this request. A guest file must first be captured or copied onto the host. Use once per requested image.",
	Fields:      map[string]string{"path": "Absolute path of the requested host image."},
}
